package ots

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// The proofs in testdata are the reference client's examples
// (github.com/opentimestamps/opentimestamps-client/examples, LGPL-3.0).

func load(t *testing.T, name string) (*File, []byte) {
	b, err := os.ReadFile("testdata/" + name + ".ots")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile("testdata/" + name)
	f, err := Parse(b)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if d := sha256.Sum256(data); !bytes.Equal(d[:], f.Digest) {
		t.Fatalf("%s: proof is not for its file", name)
	}
	// Writing it back gives the same bytes as the reference client.
	if !bytes.Equal(f.Marshal(), b) {
		t.Errorf("%s: re-serialized proof differs from the original", name)
	}
	return f, b
}

func TestParseReferenceProofs(t *testing.T) {
	f, _ := load(t, "hello-world.txt")
	complete, heights, _ := Status(f)
	if !complete || len(heights) == 0 || heights[0] != 358391 {
		t.Errorf("hello-world: want Bitcoin block 358391, got %v %v", complete, heights)
	}
	g, _ := load(t, "incomplete.txt")
	if complete, _, pending := Status(g); complete || len(pending) == 0 {
		t.Errorf("incomplete: want pending only, got complete=%v pending=%v", complete, pending)
	}
}

// Verify against a fake explorer serving the real header of block 358391.
func TestVerifyAgainstHeader(t *testing.T) {
	f, _ := load(t, "hello-world.txt")
	const hash = "000000000000000003e892881a8cdcdc117c06d444057c98b6f04a9ee75a2319"
	header := os.Getenv("OTS_BLOCK_358391_HEADER")
	if header == "" {
		b, err := os.ReadFile("testdata/block-358391.header")
		if err != nil {
			t.Skip("no block header available")
		}
		header = strings.TrimSpace(string(b))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/block-height/358391":
			w.Write([]byte(hash))
		case "/block/" + hash + "/header":
			w.Write([]byte(header))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := NewClient()
	c.Explorer = srv.URL
	res := c.Verify(context.Background(), f)
	ok := false
	for _, r := range res {
		if r.OK && r.Height == 358391 && r.Time.Year() == 2015 {
			ok = true
		}
	}
	if !ok {
		t.Fatalf("not verified: %+v", res)
	}
	// The same proof for another digest must fail.
	bad, _ := Parse(f.Marshal())
	bad.Digest = append([]byte{}, bad.Digest...)
	bad.Digest[0] ^= 1
	for _, r := range c.Verify(context.Background(), bad) {
		if r.OK {
			t.Fatal("tampered proof verified")
		}
	}
}

func TestRoundTrip(t *testing.T) {
	d := sha256.Sum256([]byte("x"))
	f := &File{Digest: d[:], Root: &Timestamp{Msg: d[:]}}
	n, _ := f.Root.add(Op{Tag: opAppend, Arg: []byte{1, 2, 3}})
	n, _ = n.add(Op{Tag: opSHA256})
	n.Attestations = append(n.Attestations, Attestation{tagPending, append([]byte{byte(len("https://x"))}, "https://x"...)})
	g, err := Parse(f.Marshal())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(g.Marshal(), f.Marshal()) {
		t.Fatal("round trip changed the proof")
	}
	_, _, p := Status(g)
	if len(p) != 1 || p[0] != "https://x" {
		t.Fatalf("pending: %v", p)
	}
	_ = hex.EncodeToString
}

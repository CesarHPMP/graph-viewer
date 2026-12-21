package tsa

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/digitorus/timestamp"
)

// fakeTSA signs with a self-signed certificate that names ICP-Brasil; shift
// changes the nonce it answers with.
func fakeTSA(t *testing.T, shift int64) *httptest.Server {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Fake ACT", Organization: []string{"ICP-Brasil"}},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageTimeStamping}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		req, err := timestamp.ParseRequest(body)
		if err != nil {
			t.Error(err)
			return
		}
		ts := timestamp.Timestamp{HashAlgorithm: crypto.SHA256, HashedMessage: req.HashedMessage, Time: time.Now(), Policy: []int{1, 2, 3},
			Nonce: new(big.Int).Add(req.Nonce, big.NewInt(shift)), AddTSACertificate: true}
		resp, err := ts.CreateResponseWithOpts(cert, key, crypto.SHA256)
		if err != nil {
			t.Error(err)
		}
		w.Write(resp)
	}))
}

func TestStampNonce(t *testing.T) {
	digest := sha256.Sum256([]byte("log"))
	good := fakeTSA(t, 0)
	defer good.Close()
	_, info, err := Stamp(context.Background(), Config{URL: good.URL}, digest[:])
	if err != nil || !info.ICPBrasil {
		t.Fatalf("matching nonce: %+v, %v", info, err)
	}
	bad := fakeTSA(t, 1)
	defer bad.Close()
	if _, _, err := Stamp(context.Background(), Config{URL: bad.URL}, digest[:]); err == nil || !strings.Contains(err.Error(), "nonce") {
		t.Errorf("a reply with another nonce was accepted: %v", err)
	}
}

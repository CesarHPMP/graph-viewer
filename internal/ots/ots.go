// Package ots creates, upgrades and verifies OpenTimestamps proofs (.ots
// files) for a SHA-256 digest, in the format of the reference client
// (github.com/opentimestamps/python-opentimestamps), so the official "ots"
// tool and opentimestamps.org read them too.
//
// Stamping sends the digest (with a random nonce, so the calendars never see
// it) to public calendar servers. They answer at once with a pending proof;
// a few hours later, once the calendars' transaction is in a Bitcoin block,
// Upgrade fetches the complete proof, and Verify checks it against the block
// header, which proves the digest existed before that block's time.
package ots

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"golang.org/x/crypto/ripemd160" //nolint:staticcheck // part of the OTS format
	"golang.org/x/crypto/sha3"
)

// Magic is the header of a detached .ots file.
var Magic = []byte("\x00OpenTimestamps\x00\x00Proof\x00\xbf\x89\xe2\xe8\x84\xe8\x92\x94")

// Calendars are the public calendars the reference client uses by default.
var Calendars = []string{
	"https://a.pool.opentimestamps.org",
	"https://b.pool.opentimestamps.org",
	"https://a.pool.eternitywall.com",
	"https://ots.btc.catallaxy.com",
}

// KnownCalendars are the calendars a pending proof may point to (the pools
// above hand out these addresses). Upgrade asks only these.
var KnownCalendars = []string{
	"https://alice.btc.calendar.opentimestamps.org",
	"https://bob.btc.calendar.opentimestamps.org",
	"https://finney.calendar.eternitywall.com",
	"https://btc.calendar.catallaxy.com",
}

var (
	tagPending = []byte{0x83, 0xdf, 0xe3, 0x0d, 0x2e, 0xf9, 0x0c, 0x8e}
	tagBitcoin = []byte{0x05, 0x88, 0x96, 0x0d, 0x73, 0xd7, 0x19, 0x01}
)

// Op is one operation on a message: a tag and, for append and prepend, an
// argument.
type Op struct {
	Tag byte
	Arg []byte
}

const (
	opSHA1    = 0x02
	opRIPEMD  = 0x03
	opSHA256  = 0x08
	opKeccak  = 0x67
	opAppend  = 0xf0
	opPrepend = 0xf1
	opReverse = 0xf2
	opHexlify = 0xf3
)

func (o Op) apply(msg []byte) ([]byte, error) {
	switch o.Tag {
	case opAppend:
		return append(append([]byte{}, msg...), o.Arg...), nil
	case opPrepend:
		return append(append([]byte{}, o.Arg...), msg...), nil
	case opSHA256:
		s := sha256.Sum256(msg)
		return s[:], nil
	case opSHA1:
		s := sha1.Sum(msg)
		return s[:], nil
	case opRIPEMD:
		h := ripemd160.New()
		h.Write(msg)
		return h.Sum(nil), nil
	case opKeccak:
		h := sha3.NewLegacyKeccak256()
		h.Write(msg)
		return h.Sum(nil), nil
	case opReverse:
		r := make([]byte, len(msg))
		for i := range msg {
			r[i] = msg[len(msg)-1-i]
		}
		return r, nil
	case opHexlify:
		return []byte(hex.EncodeToString(msg)), nil
	}
	return nil, fmt.Errorf("unknown operation 0x%02x", o.Tag)
}

func (o Op) key() string { return string(append([]byte{o.Tag}, o.Arg...)) }

func (o Op) String() string {
	switch o.Tag {
	case opAppend:
		return "append " + hex.EncodeToString(o.Arg)
	case opPrepend:
		return "prepend " + hex.EncodeToString(o.Arg)
	case opSHA256:
		return "sha256"
	case opSHA1:
		return "sha1"
	case opRIPEMD:
		return "ripemd160"
	case opKeccak:
		return "keccak256"
	case opReverse:
		return "reverse"
	case opHexlify:
		return "hexlify"
	}
	return fmt.Sprintf("op 0x%02x", o.Tag)
}

// Attestation says where a message is anchored: a calendar's promise
// (Pending, with its URL) or a Bitcoin block (Height). Unknown kinds are
// kept as they are.
type Attestation struct {
	Tag     []byte
	Payload []byte
}

// Pending returns the calendar URL of a pending attestation.
func (a Attestation) Pending() (string, bool) {
	if !bytes.Equal(a.Tag, tagPending) {
		return "", false
	}
	r := &reader{b: a.Payload}
	u, err := r.varbytes(1000)
	if err != nil {
		return "", false
	}
	return string(u), true
}

// Bitcoin returns the block height of a Bitcoin attestation.
func (a Attestation) Bitcoin() (uint64, bool) {
	if !bytes.Equal(a.Tag, tagBitcoin) {
		return 0, false
	}
	r := &reader{b: a.Payload}
	h, err := r.varuint()
	return h, err == nil
}

func (a Attestation) String() string {
	if u, ok := a.Pending(); ok {
		return "pending at " + u
	}
	if h, ok := a.Bitcoin(); ok {
		return fmt.Sprintf("Bitcoin block %d", h)
	}
	return "unknown attestation " + hex.EncodeToString(a.Tag)
}

func (a Attestation) key() string { return string(a.Tag) + string(a.Payload) }

// Timestamp is a tree: a message, the attestations on it, and the operations
// that lead from it to further messages.
type Timestamp struct {
	Msg          []byte
	Attestations []Attestation
	Ops          []Op
	Next         []*Timestamp // Next[i] is the result of Ops[i]
}

func (t *Timestamp) add(o Op) (*Timestamp, error) {
	for i, x := range t.Ops {
		if x.key() == o.key() {
			return t.Next[i], nil
		}
	}
	m, err := o.apply(t.Msg)
	if err != nil {
		return nil, err
	}
	n := &Timestamp{Msg: m}
	t.Ops, t.Next = append(t.Ops, o), append(t.Next, n)
	return n, nil
}

// merge adds everything in o (a timestamp of the same message) to t.
func (t *Timestamp) merge(o *Timestamp) error {
	if !bytes.Equal(t.Msg, o.Msg) {
		return errors.New("can't merge timestamps of different messages")
	}
	for _, a := range o.Attestations {
		dup := false
		for _, b := range t.Attestations {
			if a.key() == b.key() {
				dup = true
			}
		}
		if !dup {
			t.Attestations = append(t.Attestations, a)
		}
	}
	for i, op := range o.Ops {
		n, err := t.add(op)
		if err != nil {
			return err
		}
		if err := n.merge(o.Next[i]); err != nil {
			return err
		}
	}
	return nil
}

// Walk calls f for every attestation with the message it attests.
func (t *Timestamp) Walk(f func(msg []byte, a Attestation)) {
	for _, a := range t.Attestations {
		f(t.Msg, a)
	}
	for _, n := range t.Next {
		n.Walk(f)
	}
}

// File is a detached .ots proof of a SHA-256 digest.
type File struct {
	Digest []byte
	Root   *Timestamp
}

// ---- serialization -------------------------------------------------------

type writer struct{ bytes.Buffer }

func (w *writer) varuint(v uint64) {
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if v != 0 {
			b |= 0x80
		}
		w.WriteByte(b)
		if v == 0 {
			return
		}
	}
}

func (w *writer) varbytes(b []byte) { w.varuint(uint64(len(b))); w.Write(b) }

func (w *writer) op(o Op) {
	w.WriteByte(o.Tag)
	if o.Tag == opAppend || o.Tag == opPrepend {
		w.varbytes(o.Arg)
	}
}

func (w *writer) attestation(a Attestation) { w.Write(a.Tag); w.varbytes(a.Payload) }

// timestamp writes t in the reference client's order: attestations sorted,
// then operations sorted, each but the last preceded by 0xff.
func (w *writer) timestamp(t *Timestamp) {
	atts := append([]Attestation{}, t.Attestations...)
	sort.Slice(atts, func(i, j int) bool { return atts[i].key() < atts[j].key() })
	idx := make([]int, len(t.Ops))
	for i := range idx {
		idx[i] = i
	}
	sort.Slice(idx, func(i, j int) bool { return t.Ops[idx[i]].key() < t.Ops[idx[j]].key() })
	total := len(atts) + len(idx)
	n := 0
	for _, a := range atts {
		n++
		if n < total {
			w.WriteByte(0xff)
		}
		w.WriteByte(0x00)
		w.attestation(a)
	}
	for _, i := range idx {
		n++
		if n < total {
			w.WriteByte(0xff)
		}
		w.op(t.Ops[i])
		w.timestamp(t.Next[i])
	}
}

// Marshal returns the .ots file bytes.
func (f *File) Marshal() []byte {
	var w writer
	w.Write(Magic)
	w.varuint(1)
	w.WriteByte(opSHA256)
	w.Write(f.Digest)
	w.timestamp(f.Root)
	return w.Bytes()
}

type reader struct {
	b []byte
	i int
}

var errShort = errors.New("proof is truncated")

func (r *reader) byte1() (byte, error) {
	if r.i >= len(r.b) {
		return 0, errShort
	}
	r.i++
	return r.b[r.i-1], nil
}

func (r *reader) bytesN(n int) ([]byte, error) {
	if n < 0 || r.i+n > len(r.b) {
		return nil, errShort
	}
	r.i += n
	return r.b[r.i-n : r.i], nil
}

func (r *reader) varuint() (uint64, error) {
	var v uint64
	for shift := 0; shift < 64; shift += 7 {
		b, err := r.byte1()
		if err != nil {
			return 0, err
		}
		v |= uint64(b&0x7f) << shift
		if b&0x80 == 0 {
			return v, nil
		}
	}
	return 0, errors.New("number too long")
}

func (r *reader) varbytes(max int) ([]byte, error) {
	n, err := r.varuint()
	if err != nil {
		return nil, err
	}
	if int(n) > max {
		return nil, errors.New("field too long")
	}
	return r.bytesN(int(n))
}

func (r *reader) timestamp(msg []byte, depth int) (*Timestamp, error) {
	if depth > 256 {
		return nil, errors.New("proof nests too deeply")
	}
	t := &Timestamp{Msg: msg}
	one := func(tag byte) error {
		if tag == 0x00 {
			at, err := r.bytesN(8)
			if err != nil {
				return err
			}
			p, err := r.varbytes(8192)
			if err != nil {
				return err
			}
			t.Attestations = append(t.Attestations, Attestation{append([]byte{}, at...), append([]byte{}, p...)})
			return nil
		}
		o := Op{Tag: tag}
		if tag == opAppend || tag == opPrepend {
			a, err := r.varbytes(4096)
			if err != nil {
				return err
			}
			o.Arg = append([]byte{}, a...)
		}
		m, err := o.apply(msg)
		if err != nil {
			return err
		}
		n, err := r.timestamp(m, depth+1)
		if err != nil {
			return err
		}
		t.Ops, t.Next = append(t.Ops, o), append(t.Next, n)
		return nil
	}
	tag, err := r.byte1()
	if err != nil {
		return nil, err
	}
	for tag == 0xff {
		b, err := r.byte1()
		if err != nil {
			return nil, err
		}
		if err := one(b); err != nil {
			return nil, err
		}
		if tag, err = r.byte1(); err != nil {
			return nil, err
		}
	}
	return t, one(tag)
}

// Parse reads .ots file bytes.
func Parse(b []byte) (*File, error) {
	if !bytes.HasPrefix(b, Magic) {
		return nil, errors.New("not an OpenTimestamps proof")
	}
	r := &reader{b: b, i: len(Magic)}
	if v, err := r.varuint(); err != nil || v != 1 {
		return nil, errors.New("unsupported proof version")
	}
	if op, err := r.byte1(); err != nil || op != opSHA256 {
		return nil, errors.New("only SHA-256 proofs are supported")
	}
	d, err := r.bytesN(32)
	if err != nil {
		return nil, err
	}
	f := &File{Digest: append([]byte{}, d...)}
	if f.Root, err = r.timestamp(f.Digest, 0); err != nil {
		return nil, err
	}
	if r.i != len(r.b) {
		return nil, errors.New("extra bytes after the proof")
	}
	return f, nil
}

// parseTimestamp reads a calendar's answer: a timestamp of msg.
func parseTimestamp(msg, b []byte) (*Timestamp, error) {
	r := &reader{b: b}
	t, err := r.timestamp(msg, 0)
	if err != nil {
		return nil, err
	}
	if r.i != len(r.b) {
		return nil, errors.New("extra bytes after the timestamp")
	}
	return t, nil
}

// ---- network ---------------------------------------------------------------

// Client talks to calendars and to a Bitcoin block explorer.
type Client struct {
	HTTP      *http.Client
	Calendars []string
	// Explorer is an Esplora API base used to read block headers.
	Explorer string
}

// NewClient uses the default calendars and Blockstream's explorer.
func NewClient() *Client {
	return &Client{HTTP: &http.Client{Timeout: 20 * time.Second}, Calendars: Calendars, Explorer: "https://blockstream.info/api"}
}

func (c *Client) do(ctx context.Context, method, url string, body []byte) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/vnd.opentimestamps.v1")
	req.Header.Set("User-Agent", "graph-viewer-ots/1")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return b, resp.StatusCode, err
}

// Stamp submits digest to the calendars and returns a pending proof. It needs
// at least min calendars to answer.
func (c *Client) Stamp(ctx context.Context, digest []byte, min int) (*File, []string, error) {
	if len(digest) != 32 {
		return nil, nil, errors.New("digest must be 32 bytes (SHA-256)")
	}
	f := &File{Digest: append([]byte{}, digest...), Root: &Timestamp{Msg: append([]byte{}, digest...)}}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, err
	}
	n, _ := f.Root.add(Op{Tag: opAppend, Arg: nonce})
	tip, _ := n.add(Op{Tag: opSHA256})
	var ok, failed []string
	for _, cal := range c.Calendars {
		b, code, err := c.do(ctx, "POST", strings.TrimRight(cal, "/")+"/digest", tip.Msg)
		if err == nil && code != 200 {
			err = fmt.Errorf("HTTP %d", code)
		}
		var t *Timestamp
		if err == nil {
			t, err = parseTimestamp(tip.Msg, b)
		}
		if err == nil {
			err = tip.merge(t)
		}
		if err != nil {
			failed = append(failed, cal+": "+err.Error())
			continue
		}
		ok = append(ok, cal)
	}
	if len(ok) < min {
		return nil, failed, fmt.Errorf("only %d of %d calendars answered (%s)", len(ok), len(c.Calendars), strings.Join(failed, "; "))
	}
	return f, failed, nil
}

// Upgrade asks each pending calendar for its completed proof and merges what
// it gets. It reports whether anything changed.
func (c *Client) Upgrade(ctx context.Context, f *File) (bool, error) {
	type pend struct {
		node *Timestamp
		url  string
	}
	var todo []pend
	var find func(t *Timestamp)
	find = func(t *Timestamp) {
		for _, a := range t.Attestations {
			if u, ok := a.Pending(); ok {
				todo = append(todo, pend{t, u})
			}
		}
		for _, n := range t.Next {
			find(n)
		}
	}
	find(f.Root)
	changed := false
	var errs []string
	for _, p := range todo {
		if !allowedCalendar(p.url, append(append([]string{}, KnownCalendars...), c.Calendars...)) {
			errs = append(errs, p.url+": not a known calendar, skipped")
			continue
		}
		b, code, err := c.do(ctx, "GET", strings.TrimRight(p.url, "/")+"/timestamp/"+hex.EncodeToString(p.node.Msg), nil)
		if err != nil {
			errs = append(errs, p.url+": "+err.Error())
			continue
		}
		if code == 404 {
			continue // not in a block yet
		}
		if code != 200 {
			errs = append(errs, fmt.Sprintf("%s: HTTP %d", p.url, code))
			continue
		}
		t, err := parseTimestamp(p.node.Msg, b)
		if err == nil {
			err = p.node.merge(t)
		}
		if err != nil {
			errs = append(errs, p.url+": "+err.Error())
			continue
		}
		changed = true
	}
	if len(errs) > 0 && !changed {
		return false, errors.New(strings.Join(errs, "; "))
	}
	return changed, nil
}

// Only ask calendars we trust: a proof file names its calendars, and a
// tampered one must not make us fetch arbitrary URLs.
func allowedCalendar(u string, list []string) bool {
	for _, c := range list {
		if strings.TrimRight(u, "/") == strings.TrimRight(c, "/") {
			return true
		}
	}
	return false
}

// Result of checking one attestation.
type Result struct {
	Attestation string    `json:"attestation"`
	Height      uint64    `json:"height,omitempty"`
	BlockHash   string    `json:"block_hash,omitempty"`
	Time        time.Time `json:"time,omitempty"`
	OK          bool      `json:"ok"`
	Error       string    `json:"error,omitempty"`
}

// Verify checks every Bitcoin attestation in f against the block header from
// the explorer. Pending attestations are listed as not yet complete.
func (c *Client) Verify(ctx context.Context, f *File) []Result {
	var out []Result
	// Messages are recomputed from the digest, not taken from the tree.
	var walk func(t *Timestamp, msg []byte, f func([]byte, Attestation))
	walk = func(t *Timestamp, msg []byte, f func([]byte, Attestation)) {
		for _, a := range t.Attestations {
			f(msg, a)
		}
		for i, o := range t.Ops {
			if m, err := o.apply(msg); err == nil {
				walk(t.Next[i], m, f)
			}
		}
	}
	walk(f.Root, f.Digest, func(msg []byte, a Attestation) {
		r := Result{Attestation: a.String()}
		h, ok := a.Bitcoin()
		if !ok {
			r.Error = "not complete yet"
			out = append(out, r)
			return
		}
		r.Height = h
		hash, code, err := c.do(ctx, "GET", fmt.Sprintf("%s/block-height/%d", c.Explorer, h), nil)
		if err != nil || code != 200 {
			r.Error = fmt.Sprintf("could not read block %d (%v, HTTP %d)", h, err, code)
			out = append(out, r)
			return
		}
		r.BlockHash = strings.TrimSpace(string(hash))
		hdr, code, err := c.do(ctx, "GET", c.Explorer+"/block/"+r.BlockHash+"/header", nil)
		if err != nil || code != 200 {
			r.Error = fmt.Sprintf("could not read the header of block %d", h)
			out = append(out, r)
			return
		}
		raw, err := hex.DecodeString(strings.TrimSpace(string(hdr)))
		if err != nil || len(raw) != 80 {
			r.Error = "bad block header from the explorer"
			out = append(out, r)
			return
		}
		// The header's own hash must be the block hash we were given, so a
		// wrong explorer answer can't pass.
		h1 := sha256.Sum256(raw)
		h2 := sha256.Sum256(h1[:])
		rev := make([]byte, 32)
		for i := range rev {
			rev[i] = h2[31-i]
		}
		if hex.EncodeToString(rev) != r.BlockHash {
			r.Error = "block header does not hash to the block hash"
			out = append(out, r)
			return
		}
		if !bytes.Equal(raw[36:68], msg) {
			r.Error = "the proof does not match the block's merkle root"
			out = append(out, r)
			return
		}
		ts := int64(raw[68]) | int64(raw[69])<<8 | int64(raw[70])<<16 | int64(raw[71])<<24
		r.Time, r.OK = time.Unix(ts, 0).UTC(), true
		out = append(out, r)
	})
	return out
}

// ---- files -------------------------------------------------------------

// ProofPath is where the proof of a file is kept: next to it, plus ".ots".
func ProofPath(path string) string { return path + ".ots" }

// Read loads a proof file.
func Read(path string) (*File, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

// Write saves a proof, replacing it atomically.
func Write(path string, f *File) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, f.Marshal(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Status summarises a proof: "complete (Bitcoin block N)" or "pending".
func Status(f *File) (complete bool, heights []uint64, pending []string) {
	f.Root.Walk(func(_ []byte, a Attestation) {
		if h, ok := a.Bitcoin(); ok {
			heights = append(heights, h)
			complete = true
		} else if u, ok := a.Pending(); ok {
			pending = append(pending, u)
		}
	})
	return
}

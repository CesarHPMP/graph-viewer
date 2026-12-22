// Package audit writes forensic audit logs: an append-only JSON Lines file in
// which every entry carries the SHA-256 of the entry before it, so changing,
// removing or reordering any line breaks the chain from there on.
//
// A crawl's log records the tool and its options, the SHA-256 of every input
// file, every API request and response (status, server date, size and the
// SHA-256 of the raw body, which is kept in evidence/<sha256>.gz), every line
// the crawler printed, and the SHA-256 of every output file. Verify checks all
// of it again later.
//
// The chain shows edits made after the fact, but someone able to rewrite the
// whole file could also recompute it. Write the final hash (shown at the end
// of every run) into your case notes or a report: that pins the log as it was.
package audit

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
)

// FileName is the audit log's name inside its folder.
const FileName = "audit.jsonl"

// Genesis is the "prev" of a log's first entry.
const Genesis = "0000000000000000000000000000000000000000000000000000000000000000"

// Entry is one line of the log. Hash is the SHA-256 of the line written
// without its "hash" field, and that line includes Prev.
type Entry struct {
	Seq  int            `json:"seq"`
	Time string         `json:"time"` // this computer's clock, UTC
	Kind string         `json:"kind"`
	Data map[string]any `json:"data,omitempty"`
	Prev string         `json:"prev"`
	Hash string         `json:"hash,omitempty"`
}

// Log is an open audit log. It is safe for concurrent use.
type Log struct {
	mu       sync.Mutex
	dir      string
	f        *os.File
	prev     string
	seq      int
	secrets  []string
	evidence bool
	lost     error // the first entry that could not be written
}

// Create starts a new audit log in dir (which is created if needed). Any
// string in secrets is replaced by "***" wherever it would be written.
// With evidence set, raw API responses are kept in dir/evidence.
func Create(dir string, secrets []string, evidence bool) (*Log, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	p := filepath.Join(dir, FileName)
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("%s already exists: an audit log is never overwritten, pick a new folder", p)
	}
	if err != nil {
		return nil, err
	}
	l := &Log{dir: dir, f: f, prev: Genesis, evidence: evidence}
	for _, s := range secrets {
		if s != "" {
			l.secrets = append(l.secrets, s)
		}
	}
	return l, nil
}

// Dir is the folder the log is in.
func (l *Log) Dir() string { return l.dir }

// Path is the log file's path.
func (l *Log) Path() string { return filepath.Join(l.dir, FileName) }

// Head is the hash of the last entry written.
func (l *Log) Head() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.prev
}

func (l *Log) redact(s string) string {
	for _, k := range l.secrets {
		s = strings.ReplaceAll(s, k, "***")
	}
	return s
}

// Entries is the number of entries written.
func (l *Log) Entries() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.seq
}

// Add appends one entry and returns its hash.
func (l *Log) Add(kind string, data map[string]any) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	h, err := l.add(kind, data)
	if err != nil && l.f != nil && l.lost == nil {
		l.lost = fmt.Errorf("audit log: a %s entry could not be written: %w", kind, err)
	}
	return h, err
}

func (l *Log) add(kind string, data map[string]any) (string, error) {
	if l.f == nil {
		return "", errors.New("audit log is closed")
	}
	if len(l.secrets) > 0 {
		data = redactMap(data, l.redact)
	}
	e := Entry{Seq: l.seq + 1, Time: time.Now().UTC().Format(time.RFC3339Nano), Kind: kind, Data: data, Prev: l.prev}
	body, err := marshal(e)
	if err != nil {
		return "", err
	}
	// Hash what reading the entry back gives: text that is not valid UTF-8, such
	// as an old file name, is written in one way and, once read, in another.
	e = Entry{}
	if err := json.Unmarshal(body, &e); err != nil {
		return "", err
	}
	if body, err = marshal(e); err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	e.Hash = hex.EncodeToString(sum[:])
	line, err := marshal(e)
	if err != nil {
		return "", err
	}
	if _, err := l.f.Write(append(line, '\n')); err != nil {
		return "", err
	}
	// Each entry goes to disk at once, so a crash keeps everything up to it.
	if err := l.f.Sync(); err != nil {
		return "", err
	}
	l.seq, l.prev = e.Seq, e.Hash
	return e.Hash, nil
}

// File records a file's SHA-256 and size under kind ("input", "output").
// A missing file is recorded as missing.
func (l *Log) File(kind, role, path string) error {
	d := map[string]any{"role": role, "path": path}
	sum, n, err := HashFile(path)
	if err != nil {
		d["missing"] = err.Error()
	} else {
		d["sha256"], d["bytes"] = sum, n
	}
	_, err = l.Add(kind, d)
	return err
}

// Close writes the closing entry and returns the log's final hash.
func (l *Log) Close(data map[string]any) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	h, err := l.add("end", data)
	if cerr := l.f.Close(); err == nil {
		err = cerr
	}
	l.f = nil
	// Entries lost on the way (a full disk, say) make the whole log fail.
	return h, cmp.Or(l.lost, err)
}

// Writer returns an io.Writer that records every complete line written to it
// as a kind entry, then passes the bytes on to next.
func (l *Log) Writer(kind string, next io.Writer) io.Writer {
	return &lineWriter{l: l, kind: kind, next: next}
}

type lineWriter struct {
	l    *Log
	kind string
	next io.Writer
	buf  []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		if _, err := w.l.Add(w.kind, map[string]any{"text": string(w.buf[:i])}); err != nil {
			return 0, err
		}
		w.buf = w.buf[i+1:]
	}
	return w.next.Write(p)
}

// Flush records a final line that had no newline.
func (w *lineWriter) Flush() {
	if len(w.buf) > 0 {
		w.l.Add(w.kind, map[string]any{"text": string(w.buf)})
		w.buf = nil
	}
}

// FlushWriter records what is left in a writer made by Writer.
func FlushWriter(w io.Writer) {
	if lw, ok := w.(*lineWriter); ok {
		lw.Flush()
	}
}

// Transport wraps an HTTP transport so that every request and its response
// are recorded. Bodies are read whole, hashed, kept as evidence and handed on
// unchanged.
func (l *Log) Transport(next http.RoundTripper) http.RoundTripper {
	if next == nil {
		next = http.DefaultTransport
	}
	return &transport{l: l, next: next}
}

type transport struct {
	l    *Log
	next http.RoundTripper
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	// A request the log can't record is not made: its answer could not be shown as evidence.
	id, err := t.l.Add("request", map[string]any{"method": req.Method, "url": req.URL.String()})
	if err != nil {
		return nil, err
	}
	resp, err := t.next.RoundTrip(req)
	if err != nil {
		t.l.Add("response", map[string]any{"request": id, "error": err.Error()})
		return nil, err
	}
	body, rerr := io.ReadAll(resp.Body)
	resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	sum := sha256.Sum256(body)
	h := hex.EncodeToString(sum[:])
	d := map[string]any{
		"request": id, "status": resp.StatusCode, "bytes": len(body), "sha256": h,
		"server_date": resp.Header.Get("Date"), "content_type": resp.Header.Get("Content-Type"),
	}
	if rerr != nil {
		d["read_error"] = rerr.Error()
	}
	if f := resp.Header.Get("X-Gv-Reused-Fetched-At"); f != "" {
		// Served from answers saved by an earlier run (--reuse).
		d["reused"] = true
		d["first_fetched"] = f
	}
	if t.l.evidence {
		rel, err := t.l.keep(h, body)
		if err != nil {
			d["evidence_error"] = err.Error()
		} else {
			d["evidence"] = rel
		}
	}
	if _, err := t.l.Add("response", d); err != nil {
		return nil, err
	}
	if rerr != nil {
		return nil, rerr
	}
	return resp, nil
}

// Attach keeps a file's bytes as evidence by SHA-256, as kept responses are,
// and records it as an "attachment" entry: data plus the file's name, hash,
// size and kept copy. It returns the entry's hash.
func (l *Log) Attach(name string, body []byte, data map[string]any) (string, error) {
	sum := sha256.Sum256(body)
	h := hex.EncodeToString(sum[:])
	rel, err := l.keep(h, body)
	if err != nil {
		return "", err
	}
	data["name"], data["sha256"], data["bytes"], data["evidence"] = name, h, len(body), rel
	return l.Add("attachment", data)
}

// keep stores a body as evidence/<sha256>.gz once, whatever its number of uses.
func (l *Log) keep(sum string, body []byte) (string, error) {
	rel := filepath.Join("evidence", sum+".gz")
	p := filepath.Join(l.dir, rel)
	if _, err := os.Stat(p); err == nil {
		return rel, nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return "", err
	}
	zw := gzip.NewWriter(tmp)
	_, err = zw.Write(body)
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), p)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return rel, nil
}

// HashFile returns a file's SHA-256 (hex) and size.
func HashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// marshal is json.Marshal without HTML escaping, so that the bytes hashed are
// the bytes a reader sees.
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

func redactMap(m map[string]any, f func(string) string) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		switch x := v.(type) {
		case string:
			out[k] = f(x)
		case []string:
			y := make([]string, len(x))
			for i, s := range x {
				y[i] = f(s)
			}
			out[k] = y
		case map[string]any:
			out[k] = redactMap(x, f)
		default:
			out[k] = v
		}
	}
	return out
}

// Problem is one thing Verify found wrong.
type Problem struct {
	Line int    `json:"line"`
	What string `json:"what"`
}

// Report is the result of Verify.
type Report struct {
	Path      string    `json:"path"`
	Entries   int       `json:"entries"`
	Head      string    `json:"head"`
	Closed    bool      `json:"closed"`
	Responses int       `json:"responses"`
	Evidence  int       `json:"evidence_checked"`
	Files     int       `json:"files_checked"`   // files that match their hash
	Unmatched int       `json:"files_unmatched"` // input files gone or changed since: notes, not problems
	Problems  []Problem `json:"problems"`
	Notes     []string  `json:"notes"`
	// Timestamps are the proofs kept next to the log (see Check).
	Timestamps []ProofCheck `json:"timestamps,omitempty"`

	hashes map[string]int
}

// ReadEntries reads every well-formed entry of a log, without checking the
// chain (Verify does that).
func ReadEntries(path string) ([]Entry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	var out []Entry
	for sc.Scan() {
		var e Entry
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			out = append(out, e)
		}
	}
	return out, sc.Err()
}

// OK reports whether nothing was found wrong.
func (r Report) OK() bool { return len(r.Problems) == 0 }

// Verify re-checks an audit log: the hash chain, every kept response against
// its recorded hash, and every input and output file against its hash. dir
// may be the folder or the audit.jsonl file itself. Relative file paths are
// read against the log's folder.
func Verify(dir string) (Report, error) {
	p := dir
	if st, err := os.Stat(dir); err == nil && st.IsDir() {
		p = filepath.Join(dir, FileName)
	}
	base := filepath.Dir(p)
	r := Report{Path: p, Head: Genesis, hashes: map[string]int{}}
	f, err := os.Open(p)
	if err != nil {
		return r, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	prev, line := Genesis, 0
	bad := func(what string, a ...any) { r.Problems = append(r.Problems, Problem{line, fmt.Sprintf(what, a...)}) }
	for sc.Scan() {
		line++
		raw := sc.Bytes()
		var e Entry
		if err := json.Unmarshal(raw, &e); err != nil {
			bad("not a valid entry: %v", err)
			continue
		}
		if r.Closed {
			bad("entry after the closing entry")
		}
		if e.Seq != line {
			bad("entry number %d where %d was expected (a line was removed, added or moved)", e.Seq, line)
		}
		if e.Prev != prev {
			bad("does not follow the entry before it (prev hash differs)")
		}
		// The hash covers the exact bytes of the line without its "hash" field,
		// the last one. Writing the parsed entry again could give other bytes.
		claimed := e.Hash
		body, ok := bytes.CutSuffix(raw, []byte(`,"hash":"`+claimed+`"}`))
		if !ok {
			bad("line is not in the form it was written in")
		}
		sum := sha256.Sum256(append(slices.Clone(body), '}'))
		if got := hex.EncodeToString(sum[:]); got != claimed {
			bad("entry was changed: its contents hash to %s, it says %s", got[:12], crawl.Short(claimed))
		}
		prev = claimed
		r.Entries++
		r.hashes[claimed] = e.Seq
		switch e.Kind {
		case "end":
			r.Closed = true
		case "response", "attachment":
			if s, ok := e.Data["sha256"].(string); ok {
				if e.Kind == "response" {
					r.Responses++
				}
				if ev, ok := e.Data["evidence"].(string); ok {
					r.Evidence++
					if err := checkEvidence(filepath.Join(base, ev), s); err != nil {
						bad("kept response %s: %v", ev, err)
					}
				}
			}
		case "input", "output", "file":
			path, _ := e.Data["path"].(string)
			want, _ := e.Data["sha256"].(string)
			if want == "" {
				continue
			}
			recorded := path
			if !filepath.IsAbs(path) {
				path = filepath.Join(base, path)
			}
			// A run folder copied elsewhere (for example into a case
			// package) carries its files next to the log: check that copy,
			// not the original, which may still exist on this computer.
			if filepath.IsAbs(recorded) && filepath.Dir(path) != base {
				if moved := filepath.Join(base, filepath.Base(path)); fileExists(moved) {
					r.Notes = append(r.Notes, fmt.Sprintf("line %d: checked the copy of %s next to the log", line, path))
					path = moved
				}
			}
			got, _, err := HashFile(path)
			if got == want {
				r.Files++
			} else if e.Kind != "output" {
				r.Unmatched++
			}
			switch {
			case err != nil && e.Kind == "output":
				bad("output file %s: %v", path, err)
			case err != nil:
				r.Notes = append(r.Notes, fmt.Sprintf("line %d: %s file %s is no longer there (%v)", line, e.Kind, path, err))
			case got != want:
				if e.Kind == "output" {
					bad("output file %s was changed since the run (SHA-256 now %s, recorded %s)", path, got[:12], crawl.Short(want))
				} else {
					r.Notes = append(r.Notes, fmt.Sprintf("line %d: %s file %s has changed since the run (it may have been reused)", line, e.Kind, path))
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return r, err
	}
	r.Head = prev
	if !r.Closed {
		r.Notes = append(r.Notes, "the log has no closing entry: the run may have crashed or still be running")
	}
	return r, nil
}

func checkEvidence(path, want string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	h := sha256.New()
	if _, err := io.Copy(h, zr); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("content hashes to %s, recorded %s", got[:12], crawl.Short(want))
	}
	return nil
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// Package apicache reuses API answers saved by earlier runs, when asked to
// (--reuse 24h, or --reuse any). It only ever serves a GET answer with status
// 200 that it saved itself, never older than the age given. A reused answer
// carries the time it was first fetched, so the audit log records it as
// reused, with its original server date, and keeps its body as evidence
// exactly like a fresh one.
package apicache

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
)

// Header names put on a reused answer. The client sees HeaderFetched and
// skips its rate-limit pause for that answer.
const (
	HeaderFetched = crawl.ReusedHeader
	HeaderKey     = "X-Gv-Reused-Key"
)

// Any means answers of any age may be reused.
const Any = time.Duration(-1)

// DefaultDir is where answers are saved.
func DefaultDir() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".graph-viewer", "cache", "api")
}

// ParseAge reads "any", or a duration such as 30m, 24h or 7d.
func ParseAge(s string) (time.Duration, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "any" || s == "all" {
		return Any, nil
	}
	if strings.HasSuffix(s, "d") {
		var n float64
		if _, err := fmt.Sscanf(strings.TrimSuffix(s, "d"), "%g", &n); err == nil && n > 0 {
			return time.Duration(n * float64(24*time.Hour)), nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("--reuse takes an age such as 30m, 24h or 7d, or any")
	}
	return d, nil
}

type entry struct {
	URL     string            `json:"url"` // secrets replaced by ***
	Fetched time.Time         `json:"fetched"`
	Status  int               `json:"status"`
	Header  map[string]string `json:"header"`
	Body    []byte            `json:"body"`
}

type transport struct {
	next    http.RoundTripper
	dir     string
	maxAge  time.Duration
	secrets []string
	now     func() time.Time
}

// Wrap returns a transport that serves saved answers no older than maxAge and
// saves every new 200 answer to a GET. secrets are kept out of the cache.
func Wrap(next http.RoundTripper, dir string, maxAge time.Duration, secrets []string) http.RoundTripper {
	if next == nil {
		next = http.DefaultTransport
	}
	var s []string
	for _, x := range secrets {
		if x != "" {
			s = append(s, x)
		}
	}
	return &transport{next: next, dir: dir, maxAge: maxAge, secrets: s, now: time.Now}
}

func (t *transport) key(r *http.Request) (string, string) {
	u := r.URL.String()
	for _, s := range t.secrets {
		u = strings.ReplaceAll(u, s, "***")
	}
	sum := sha256.Sum256([]byte(r.Method + " " + u))
	return u, hex.EncodeToString(sum[:])
}

func (t *transport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodGet {
		return t.next.RoundTrip(r)
	}
	u, k := t.key(r)
	p := filepath.Join(t.dir, k[:2], k+".json")
	if b, err := os.ReadFile(p); err == nil {
		var e entry
		if json.Unmarshal(b, &e) == nil && e.URL == u && e.Status == 200 && (t.maxAge == Any || t.now().Sub(e.Fetched) <= t.maxAge) {
			h := http.Header{}
			for k, v := range e.Header {
				h.Set(k, v)
			}
			h.Set(HeaderFetched, e.Fetched.UTC().Format(time.RFC3339))
			h.Set(HeaderKey, k)
			return &http.Response{Status: "200 OK", StatusCode: 200, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
				Header: h, Body: io.NopCloser(bytes.NewReader(e.Body)), ContentLength: int64(len(e.Body)), Request: r}, nil
		}
	}
	resp, err := t.next.RoundTrip(r)
	if err != nil || resp.StatusCode != 200 {
		return resp, err
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	// A web page where data was asked for is a "busy" or maintenance notice.
	notice := strings.HasPrefix(http.DetectContentType(body), "text/html") && r.Header.Get("Accept") != "text/html"
	if notice || !cacheable(body) {
		return resp, nil
	}
	e := entry{URL: u, Fetched: t.now().UTC(), Status: 200, Body: body, Header: map[string]string{}}
	for _, h := range []string{"Date", "Content-Type"} {
		if v := resp.Header.Get(h); v != "" {
			e.Header[h] = v
		}
	}
	if b, err := json.Marshal(e); err == nil && os.MkdirAll(filepath.Dir(p), 0o700) == nil {
		tmp := p + ".tmp"
		if os.WriteFile(tmp, b, 0o600) == nil {
			os.Rename(tmp, p)
		}
	}
	return resp, nil
}

// cacheable is false for an API error sent with status 200, so it is never
// replayed: Etherscan's status "0" (rate limits, bad keys; also "no
// transactions", which only costs asking again) and TronGrid's success false.
func cacheable(body []byte) bool {
	var v struct {
		Status  any   `json:"status"`
		Success *bool `json:"success"`
	}
	if json.Unmarshal(body, &v) != nil { // not a JSON object: an Esplora list, say
		return true
	}
	return fmt.Sprint(v.Status) != "0" && (v.Success == nil || *v.Success)
}

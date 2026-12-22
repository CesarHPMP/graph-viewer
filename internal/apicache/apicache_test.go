package apicache

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReuse(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path == "/bad" {
			w.WriteHeader(500)
			return
		}
		if r.URL.Path == "/limited" { // Etherscan's rate limit comes with status 200
			w.Write([]byte(`{"status":"0","message":"NOTOK","result":"Max rate limit reached"}`))
			return
		}
		if r.URL.Path == "/busy" {
			w.Write([]byte("<html>busy</html>"))
			return
		}
		w.Write([]byte("answer " + r.URL.Query().Get("q")))
	}))
	defer srv.Close()
	dir := t.TempDir()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	tr := Wrap(nil, dir, time.Hour, []string{"SECRET"}).(*transport)
	tr.now = func() time.Time { return now }
	c := &http.Client{Transport: tr}
	get := func(path string) (string, http.Header) {
		r, err := c.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		return string(b), r.Header
	}
	if b, h := get("/a?q=1&apikey=SECRET"); b != "answer 1" || h.Get(HeaderFetched) != "" {
		t.Fatalf("first: %q %v", b, h)
	}
	if b, h := get("/a?q=1&apikey=SECRET"); b != "answer 1" || h.Get(HeaderFetched) != "2026-12-18T10:00:00Z" || calls != 1 {
		t.Fatalf("reuse: %q %v calls %d", b, h, calls)
	}
	// No secret on disk.
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if b, _ := os.ReadFile(p); strings.Contains(string(b), "SECRET") {
			t.Errorf("secret saved in %s", p)
		}
		return nil
	})
	// Too old: fetched again.
	now = now.Add(2 * time.Hour)
	get("/a?q=1&apikey=SECRET")
	if calls != 2 {
		t.Fatalf("stale answer reused, calls %d", calls)
	}
	// Errors are never saved.
	c.Get(srv.URL + "/bad")
	c.Get(srv.URL + "/bad")
	c.Get(srv.URL + "/limited")
	c.Get(srv.URL + "/limited")
	c.Get(srv.URL + "/busy") // a notice in place of the data
	c.Get(srv.URL + "/busy")
	if calls != 8 {
		t.Fatalf("error answer reused, calls %d", calls)
	}
	if d, err := ParseAge("7d"); err != nil || d != 7*24*time.Hour {
		t.Fatal(d, err)
	}
	if d, _ := ParseAge("any"); d != Any {
		t.Fatal(d)
	}
}

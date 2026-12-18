package offline

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGuard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	defer srv.Close()
	Install()
	Install() // twice is fine
	Set(true)
	defer Set(false)
	if r, err := http.Get(srv.URL); err != nil {
		t.Fatalf("local server refused: %v", err)
	} else {
		r.Body.Close()
	}
	_, err := http.Get("https://example.com/")
	var oe *Error
	if !errors.As(err, &oe) || oe.Host != "example.com" {
		t.Fatalf("outside host not refused: %v", err)
	}
	for h, want := range map[string]bool{"192.168.1.5": true, "10.0.0.2": true, "node.local": true, "8.8.8.8": false, "mempool.space": false, "::1": true} {
		if Local(h) != want {
			t.Errorf("Local(%q) = %v", h, !want)
		}
	}
}

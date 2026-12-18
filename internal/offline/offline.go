// Package offline enforces offline mode: while it is on, every HTTP request
// the program makes through http.DefaultTransport is refused unless it goes
// to this computer or the local network (your own Bitcoin node, for
// example). Nothing about the case leaves the machine.
package offline

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
)

var on atomic.Bool

// Allowed are extra host names allowed while offline (GV_OFFLINE_ALLOW,
// comma separated).
var Allowed = map[string]bool{}

// Install wraps http.DefaultTransport once. GV_OFFLINE=1 starts it on.
func Install() {
	if _, ok := http.DefaultTransport.(*guard); ok {
		return
	}
	http.DefaultTransport = &guard{next: http.DefaultTransport}
	if v := os.Getenv("GV_OFFLINE"); v == "1" || strings.EqualFold(v, "true") {
		on.Store(true)
	}
	for _, h := range strings.Split(os.Getenv("GV_OFFLINE_ALLOW"), ",") {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			Allowed[h] = true
		}
	}
}

// Set turns offline mode on or off.
func Set(v bool) { on.Store(v) }

// On reports whether offline mode is on.
func On() bool { return on.Load() }

// Local reports whether host (no port) is this computer or the local network.
func Local(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	if h == "localhost" || Allowed[h] {
		return true
	}
	for _, s := range []string{".localhost", ".local", ".lan", ".internal", ".home.arpa"} {
		if strings.HasSuffix(h, s) {
			return true
		}
	}
	ip := net.ParseIP(strings.Trim(h, "[]"))
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast())
}

// Error is returned for a request refused while offline.
type Error struct{ Host string }

func (e *Error) Error() string {
	return fmt.Sprintf("offline mode: not contacting %s (only this computer and the local network are allowed)", e.Host)
}

type guard struct{ next http.RoundTripper }

func (g *guard) RoundTrip(r *http.Request) (*http.Response, error) {
	if on.Load() && !Local(r.URL.Hostname()) {
		if r.Body != nil {
			r.Body.Close()
		}
		return nil, &Error{Host: r.URL.Hostname()}
	}
	return g.next.RoundTrip(r)
}

package osint

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
)

// Search engines return pages that don't hold the address. Only a text that
// shows it is a mention, with an excerpt; the others are possible mentions.
func TestMentionsConfirmed(t *testing.T) {
	const addr = "1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNa"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/web":
			w.Write([]byte(`{"web":{"results":[{"title":"What is a bitcoin address?","url":"https://example.com/a","description":"A bitcoin address is a string"},
				{"title":"Report","url":"https://example.com/b","description":"Paid <strong>` + addr + `</strong>&nbsp;in May"}]}}`))
		case "/hn/search":
			w.Write([]byte(`{"nbHits":40,"hits":[{"objectID":"1","story_title":"Other","comment_text":"nothing here"}]}`))
		case "/token":
			w.Write([]byte(`{"access_token":"t","expires_in":3600}`))
		case "/reddit/search":
			w.Write([]byte(`{"data":{"children":[{"data":{"title":"Scam","permalink":"/r/x","selftext":"sent to ` + strings.ToLower(addr) + `"}}]}}`))
		default:
			w.Write([]byte(`{"result":"fail","data":null}`))
		}
	}))
	defer srv.Close()
	old := []string{NinjasticAPI, HNAPI, RedditAuth, RedditAPI, BraveAPI}
	NinjasticAPI, HNAPI, RedditAuth, RedditAPI, BraveAPI = srv.URL+"/ninja", srv.URL+"/hn", srv.URL+"/token", srv.URL+"/reddit", srv.URL+"/web"
	defer func() { NinjasticAPI, HNAPI, RedditAuth, RedditAPI, BraveAPI = old[0], old[1], old[2], old[3], old[4] }()
	r := &runner{ctx: context.Background(), hc: srv.Client(), log: crawl.Log{Out: io.Discard, Err: io.Discard}, cfg: Config{WebKey: "k", RedditID: "i", RedditSecret: "s"}}
	f := &Finding{Address: addr}
	r.mentions([]*Finding{f})
	m := f.Mentions
	if m.Total != 2 || m.Counts["web"] != 1 || m.Counts["reddit"] != 1 || m.Counts["hackernews"] != 0 {
		t.Fatalf("confirmed: %+v", m)
	}
	want := "https://example.com/b (Report): “Paid " + addr + " in May”\npossible mention, not confirmed: https://example.com/a (What is a bitcoin address?)"
	if got := m.Links("web"); got != want {
		t.Errorf("web links:\n%s", got)
	}
	if got := m.Links("hackernews"); !strings.HasPrefix(got, "possible mention") || !strings.HasSuffix(got, "the source reports 40 in all") {
		t.Errorf("hacker news links:\n%s", got)
	}
	if len(f.Unchecked) != 1 || f.Unchecked[0] != "bitcointalk" {
		t.Errorf("BitcoinTalk's failure read as an answer: %v", f.Unchecked)
	}
	// Alone, a page without the address raises no flag.
	g := &Finding{Mentions: &Mentions{Items: []Mention{{Source: "web"}}}}
	if (&runner{}).flag(g); len(g.Flags) != 0 {
		t.Errorf("flags: %v", g.Flags)
	}
}

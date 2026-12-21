package watch

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/osint"
)

func TestStoreAndDiff(t *testing.T) {
	p := filepath.Join(t.TempDir(), "w.json")
	s, _ := Load(p)
	if !s.Notify.Desktop {
		t.Fatal("desktop alerts should start on")
	}
	if _, err := s.Add("not-an-address", "", ""); err == nil {
		t.Fatal("accepted a bad address")
	}
	s.Add("0x28c6c06298d514db089934071355e5743bf21d60", "a", "")
	s.Add("0x28C6C06298D514DB089934071355E5743BF21D60", "b", "")
	if len(s.Entries) != 1 || s.Entries[0].Note != "b" || s.Entries[0].Chain != "eth" {
		t.Fatalf("%+v", s.Entries)
	}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s2, _ := Load(p)
	if len(s2.Entries) != 1 || !s2.Remove("0x28c6c06298d514db089934071355e5743bf21d60", "") || len(s2.Entries) != 0 {
		t.Fatal("reload/remove")
	}
	if d := diff(State{Amount: 1, TxCount: 3, Unit: "BTC"}, State{Amount: 1, TxCount: 3, Unit: "BTC"}); d != "" {
		t.Fatal("no change reported as", d)
	}
	d := diff(State{Amount: 1.5, TxCount: 3, Unit: "BTC"}, State{Amount: 0.25, TxCount: 5, Unit: "BTC", USDT: 10})
	if !strings.Contains(d, "+2 transaction(s)") || !strings.Contains(d, "1.5 → 0.25 BTC") || !strings.Contains(d, "USDT 0 → 10") {
		t.Fatal(d)
	}
}

func TestSend(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.URL.Path+" "+r.Header.Get("Title")+" "+string(b))
		if strings.Contains(r.URL.Path, "badtoken") {
			w.WriteHeader(401)
		}
	}))
	defer srv.Close()
	old := TelegramAPI
	TelegramAPI = srv.URL
	defer func() { TelegramAPI = old }()
	title, body := Message([]Change{{Address: "34xp4vRoCGJym3xR7yCVPFHoCNxv4Twseo", Note: "cold", What: "+1 transaction(s)"}})
	out := Send(context.Background(), Notify{Ntfy: srv.URL + "/topic", TelegramToken: "123:abc", TelegramChat: "42"}, title, body, nil)
	if strings.Join(out, ";") != "ntfy: sent;telegram: sent" || len(got) != 2 || !strings.Contains(got[0], "/topic Funds moved: 34xp4vRo") || !strings.Contains(got[1], "/bot123:abc/sendMessage") || !strings.Contains(got[1], "chat_id=42") {
		t.Fatal(out, got)
	}
	out = Send(context.Background(), Notify{TelegramToken: "badtoken", TelegramChat: "1"}, title, body, nil)
	if !strings.Contains(out[0], "not sent (HTTP 401)") || strings.Contains(out[0], "badtoken") {
		t.Fatal(out)
	}
}

func TestFailed(t *testing.T) {
	ok := osint.Finding{Balance: &osint.Balance{Unit: "ETH"}}
	partial := osint.Finding{Balance: &osint.Balance{Unit: "ETH"}, Errors: []string{"balance: USDT balance: HTTP 500"}}
	if failed(ok) || !failed(partial) || !failed(osint.Finding{}) {
		t.Error("a check with a failed balance read must keep the last state")
	}
}

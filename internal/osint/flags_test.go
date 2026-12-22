package osint

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/labels"
	"github.com/CesarHPMP/graph-viewer/internal/tags"
)

// The same cases as the isExchange test in frontend/test.
func TestIsExchange(t *testing.T) {
	data, err := os.ReadFile("../../testdata/exchange-names.json")
	var cases [][3]any
	if err != nil || json.Unmarshal(data, &cases) != nil || len(cases) == 0 {
		t.Fatal("no cases", err)
	}
	for _, c := range cases {
		if got := isExchange(c[0].(string), c[1].(string)); got != c[2] {
			t.Errorf("isExchange(%q, %q) = %v", c[0], c[1], got)
		}
	}
}

// The same cases as the ownerConflict test in frontend/test.
func TestOwnerConflict(t *testing.T) {
	data, err := os.ReadFile("../../testdata/owner-conflicts.json")
	var cases [][4]any
	if err != nil || json.Unmarshal(data, &cases) != nil || len(cases) == 0 {
		t.Fatal("no cases", err)
	}
	for _, c := range cases {
		f := Finding{Owner: &labels.Entity{Name: c[0].(string), Category: c[1].(string), Label: c[2].(string)}}
		if got := f.OwnerConflict() != ""; got != c[3] {
			t.Errorf("OwnerConflict(%v) = %v", c, got)
		}
	}
}

// A hack named after an exchange is no exchange, and an old copy of Tether's
// blacklist is neither abuse nor a name, so the label also says whose it is.
func TestAttributionFlags(t *testing.T) {
	_, listed, err := tags.ParsePack([]byte("label: USDT_blacklisted\ncategory: black_list\nlastmod: 2023-02-22\ntags:\n- address: '0xa'\n"), "p.yaml")
	if err != nil {
		t.Fatal(err)
	}
	hack := tags.Tag{Label: "binance hack", Abuse: "service_hack"}
	for _, c := range []struct {
		name, flags, summary string
		f                    Finding
	}{
		{"hack", "ABUSE NAMED", "binance hack", Finding{LocalTags: []tags.Tag{hack}}},
		{"hack and exchange", "ABUSE EXCHANGE", "binance hack", Finding{LocalTags: []tags.Tag{hack}, Tag: "Binance 14"}},
		{"uncategorised hacker", "NAMED", "Upbit Hacker 4.5", Finding{Tag: "Upbit Hacker 4.5"}},
		{"old blacklist", "BLACKLIST_TAG", "USDT_blacklisted as of 2023-02-22 (black_list)", Finding{LocalTags: listed}},
		{"old blacklist, known owner", "BLACKLIST_TAG NAMED", "USDT_blacklisted as of 2023-02-22 (black_list) · Metamask", Finding{LocalTags: listed, Owner: &labels.Entity{Name: "Metamask", Category: "DeFi Protocol"}}},
		{"exchange and crime by one source", "LABEL_CONFLICT", "conflicting labels: Binance (Exchange) / Blackmail (Crime)", Finding{Owner: &labels.Entity{Name: "Binance", Category: "Exchange", Label: "Blackmail (Crime)"}}},
		{"another source names the exchange", "LABEL_CONFLICT EXCHANGE", "conflicting labels: Binance (Exchange) / Scam (Crime) · Binance 14", Finding{Tag: "Binance 14", Owner: &labels.Entity{Name: "Binance", Category: "Exchange", Label: "Scam (Crime)"}}},
	} {
		(&runner{}).flag(&c.f)
		if got := strings.Join(c.f.Flags, " "); got != c.flags || c.f.Summary() != c.summary || !c.f.Notable() {
			t.Errorf("%s: flags %q, label %q, notable %v", c.name, got, c.f.Summary(), c.f.Notable())
		}
	}
}

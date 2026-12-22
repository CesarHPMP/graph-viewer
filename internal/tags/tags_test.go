package tags

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const pack = `title: Test pack
creator: Someone
category: exchange
source: https://example.com/proof
confidence: service_data
lastmod: 2024-01-02
tags:
- address: '0xAbC0000000000000000000000000000000000001'
  currency: ETH
  label: Ex A
- address: 1CaseSensitive
  label: Ex B
  category: miner
- address: 1NoLabel
`

func TestParseInheritsHeader(t *testing.T) {
	p, ts, err := ParsePack([]byte(pack), "x.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "Test pack" || p.Tags != 3 || len(p.SHA256) != 64 {
		t.Fatalf("pack %+v", p)
	}
	if ts[0].Category != "exchange" || ts[0].Source != "https://example.com/proof" || ts[0].LastMod != "2024-01-02" || ts[1].Category != "miner" {
		t.Fatalf("tags %+v", ts)
	}
	if ts[2].Label != "" || ts[2].Category != "exchange" {
		t.Fatalf("a tag with only the header category still counts: %+v", ts[2])
	}
}

func TestLibraryLookupAndOwnFirst(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "graphsense"), 0o755)
	os.WriteFile(filepath.Join(dir, "graphsense", "p.yaml"), []byte(pack), 0o644)
	path, sum, err := Write(dir, Header{Title: "My case", Creator: "Examiner", Source: "seizure report 12/2026", Category: "user"},
		[]NewTag{{Address: "0xabc0000000000000000000000000000000000001", Currency: "eth", Label: "Suspect wallet"}, {Address: "", Label: "x"}}, time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC))
	if err != nil || len(sum) != 64 || !strings.HasSuffix(path, filepath.Join("mine", "My_case.yaml")) {
		t.Fatal(path, sum, err)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "'0xabc0000000000000000000000000000000000001'") || !strings.Contains(string(b), "lastmod: \"2026-12-18\"") && !strings.Contains(string(b), "lastmod: '2026-12-18'") {
		t.Fatalf("yaml:\n%s", b)
	}
	l, err := Load(dir)
	if err != nil || len(l.Packs) != 2 || len(l.Errors) != 0 {
		t.Fatal(l, err)
	}
	ts := l.Lookup("0xABC0000000000000000000000000000000000001")
	if len(ts) != 2 || ts[0].Label != "Suspect wallet" || ts[0].Creator != "Examiner" || ts[1].Label != "Ex A" {
		t.Fatalf("lookup %+v", ts)
	}
	if len(l.Lookup("1casesensitive")) != 0 || len(l.Lookup("1CaseSensitive")) != 1 {
		t.Fatal("base58 addresses are case-sensitive")
	}
	if Summary(ts) != "Suspect wallet (user) +1 more" {
		t.Fatal(Summary(ts))
	}
	// Same title again never overwrites.
	p2, _, _ := Write(dir, Header{Title: "My case", Creator: "Examiner"}, []NewTag{{Address: "1A", Label: "y"}}, time.Now())
	if p2 == path {
		t.Fatal("overwrote a pack")
	}
}

func TestImport(t *testing.T) {
	dir := t.TempDir()
	p1, pk, err := Import(dir, "colleague.yaml", []byte(pack))
	if err != nil || pk.Tags != 3 {
		t.Fatal(err)
	}
	p2, _, _ := Import(dir, "colleague.yaml", []byte(pack))
	if p1 != p2 {
		t.Fatal("re-importing the same file made a copy")
	}
	if _, _, err := Import(dir, "bad.yaml", []byte("not: [a pack")); err == nil {
		t.Fatal("broken file accepted")
	}
}

// A blacklist says what happened to an address, so a tag that names it goes first.
func TestBlacklistRanksLast(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.yaml"), []byte("tags:\n- {address: '0xa', label: listed, category: black_list, lastmod: 2023-02-22}\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.yaml"), []byte("tags:\n- {address: '0xa', label: MetaMask}\n"), 0o644)
	l, err := Load(dir)
	if ts := l.Lookup("0xa"); err != nil || len(ts) != 2 || ts[0].Label != "MetaMask" || ts[1].Label != "listed as of 2023-02-22" {
		t.Errorf("got %+v (%v)", ts, err)
	}
}

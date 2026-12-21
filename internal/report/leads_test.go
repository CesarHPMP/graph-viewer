package report

import "testing"

// Every chain's name for a cut-short history is an open lead.
func TestOpenLeadsTruncated(t *testing.T) {
	nodes := table{role: "nodes", col: map[string]int{"address": 0, "role": 1, "hub_reason": 2}, rows: [][]string{
		{"btc", "HUB_TERMINAL", "history_truncated"},
		{"eth", "HUB_TERMINAL", "history_possibly_truncated"},
		{"tron", "HUB_TERMINAL", "history_over_page_limit"},
		{"hub", "HUB_TERMINAL", "high_fanout"},
	}}
	got := map[string]bool{}
	for _, l := range openLeads([]table{nodes}, "forward") {
		got[l[0]] = true
	}
	if !got["btc"] || !got["eth"] || !got["tron"] || got["hub"] {
		t.Fatalf("leads: %v", got)
	}
}

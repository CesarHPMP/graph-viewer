package crawl

import "strings"

// Address poisoning (Tsuchiya et al., USENIX Security 2025): a zero or dust
// transfer with an address that shares its first and last four characters
// with another counterparty, so a victim copying from history picks the
// look-alike. Crawlers mark such transfers in a "poisoning" edge column.

// lookKey is what a person checks of an address: four characters after the
// fixed "0x" or "T", and the last four.
func lookKey(a string) string {
	if strings.HasPrefix(a, "0x") {
		a = strings.ToLower(a)
	}
	if len(a) < 12 {
		return ""
	}
	start := 1 // Tron's T
	if strings.HasPrefix(a, "0x") {
		start = 2
	}
	return a[start:start+4] + a[len(a)-4:]
}

// Poisoned says, for each transfer given by its counterparty and whether it is
// dust, whether it looks like poisoning. It is a heuristic.
func Poisoned(counterparties []string, small []bool) []bool {
	looks := map[string]map[string]bool{}
	for _, c := range counterparties {
		k := lookKey(c)
		if looks[k] == nil {
			looks[k] = map[string]bool{}
		}
		looks[k][strings.ToLower(c)] = true
	}
	out := make([]bool, len(small))
	for i, c := range counterparties {
		out[i] = small[i] && lookKey(c) != "" && len(looks[lookKey(c)]) > 1
	}
	return out
}

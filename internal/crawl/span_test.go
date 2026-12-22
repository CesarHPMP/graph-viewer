package crawl

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestSeedSpan(t *testing.T) {
	const d = DaySeconds
	for _, c := range []struct {
		name, anchor, start, direction string
		in, out                        []int64
		want                           Span
		outside                        string
	}{
		{"every receipt", "", "", "forward", []int64{40 * d, 10 * d, 700 * d}, []int64{5 * d, 11 * d, 800 * d}, Span{10 * d, 700 * d}, "1 of the seed's 3 "},
		{"start date is the start", "", "1970-02-01", "forward", []int64{40 * d, 10 * d, 50 * d}, []int64{11 * d, 41 * d, 900 * d}, Span{40 * d, 50 * d}, "2 of the seed's 3 "},
		{"backward follows the receipts", "", "", "backward", []int64{40 * d, 10 * d}, []int64{900 * d}, Span{10 * d, 40 * d}, "0 of the seed's 2 "},
		{"anchor date alone", "1970-01-31", "", "both", []int64{29 * d}, []int64{31 * d, 330 * d}, Span{30 * d, 30 * d}, "1 of the seed's 3 "},
		{"never paid", "", "", "forward", nil, []int64{7 * d, 3 * d}, Span{3 * d, 7 * d}, "0 of the seed's 2 "},
		{"nothing since the start date", "", "2020-01-01", "forward", []int64{d}, []int64{2 * d}, Span{d, d}, "0 of the seed's 1 "},
	} {
		var out bytes.Buffer
		got, err := SeedSpan(c.anchor, c.start, c.direction, 270, c.in, c.out, Log{Out: &out, Err: io.Discard})
		if err != nil || got != c.want || !strings.Contains(out.String(), c.outside) {
			t.Errorf("%s: %v %v, want %v and %q in %s", c.name, got, err, c.want, c.outside, out.String())
		}
	}
}

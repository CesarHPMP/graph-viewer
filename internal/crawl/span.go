package crawl

import (
	"slices"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/pycsv"
)

// Span is the first and last time the money being followed reached an
// address or, going backward, left it for the address being traced.
type Span struct{ First, Last int64 }

// Spans holds each address's span.
type Spans map[string]Span

// Add widens an address's span to hold one more payment.
func (m Spans) Add(addr string, ts int64) {
	s, known := m[addr]
	if !known {
		s = Span{ts, ts}
	}
	m[addr] = Span{min(s.First, ts), max(s.Last, ts)}
}

// Window is where to look for an address's own payments: up to days after
// the money arrived (forward), before it left (backward), or both.
func (s Span) Window(direction string, days int64) (lo, hi int64) {
	w := days * DaySeconds
	switch direction {
	case "forward":
		return s.First, s.Last + w
	case "backward":
		return s.First - w, s.Last
	}
	return s.First - w, s.Last + w
}

// SeedSpan is when the seed was paid (in), or made its payments (out) if it
// never was. A start date leaves out what came before it; an anchor date
// replaces it all. The log says how many payments the window leaves out.
func SeedSpan(anchor, start, direction string, days int64, in, out []int64, log Log) (Span, error) {
	followed := map[string][]int64{"forward": out, "backward": in, "both": slices.Concat(in, out)}[direction]
	s, source, err := seedSpan(anchor, start, in, out, log)
	if err != nil {
		return s, err
	}
	log.Printf("[anchor] seed received_at = %s to %s  (%s)", ISO(s.First), ISO(s.Last), source)
	lo, hi := s.Window(direction, days)
	outside := 0
	for _, ts := range followed {
		if ts < lo || ts > hi {
			outside++
		}
	}
	if len(followed) > 0 {
		log.Printf("[anchor] %d of the seed's %d payment(s) to follow are outside its window and are not followed", outside, len(followed))
	}
	log.Printf("")
	return s, nil
}

func seedSpan(anchor, start string, in, out []int64, log Log) (Span, string, error) {
	if anchor != "" {
		ts, err := ParseDate(anchor)
		return Span{ts, ts}, "user-specified exact date " + anchor, err
	}
	since := ""
	if start != "" {
		floor, err := ParseDate(start)
		if err != nil {
			return Span{}, "", err
		}
		early := func(ts int64) bool { return ts < floor }
		lateIn, lateOut := slices.DeleteFunc(slices.Clone(in), early), slices.DeleteFunc(slices.Clone(out), early)
		if len(lateIn)+len(lateOut) > 0 {
			in, out, since = lateIn, lateOut, " on/after --start-date "+start
		} else {
			log.Errorf("  [!] no transactions found on/after --start-date %s; the date is ignored", start)
		}
	}
	switch {
	case len(in) > 0:
		return Span{slices.Min(in), slices.Max(in)}, "first and last INCOMING transactions" + since, nil
	case len(out) > 0:
		return Span{slices.Min(out), slices.Max(out)}, "no incoming transactions" + since + "; first and last outgoing ones", nil
	}
	now := time.Now().Unix()
	return Span{now, now}, "seed had no transactions at all -- defaulted to now()", nil
}

// Load reads an address's span from its row in an earlier run's nodes CSV,
// which has no last_received_at if that run's version did not write it.
func (m Spans) Load(addr string, r *pycsv.Row) {
	for _, c := range []string{"received_at", "last_received_at"} {
		if ts, ok := ParseInt(r.String(c)).(int64); ok {
			m.Add(addr, ts)
		}
	}
}

// Cells are an address's received_at and last_received_at, empty if unknown.
func (m Spans) Cells(addr string) (first, last pycsv.Value) {
	if s, known := m[addr]; known {
		return s.First, s.Last
	}
	return nil, nil
}

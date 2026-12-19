package crawl

import (
	"reflect"
	"testing"
)

func TestPoisoned(t *testing.T) {
	real, fake := "0xAbCd000000000000000000000000000000001234", "0xabcd999999999999999999999999999999991234"
	other := "0x5555000000000000000000000000000000006666"
	got := Poisoned([]string{real, fake, other, real, "TJRabPrwbZy45sbavfcjinPJC18kjpRTv8"}, []bool{false, true, true, true, true})
	// The real counterparty's dust is flagged too: the heuristic can't tell
	// which of two look-alikes is the planted one.
	if want := []bool{false, true, false, true, false}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

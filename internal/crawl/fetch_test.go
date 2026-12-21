package crawl

import "testing"

func TestSafeCellAndScale(t *testing.T) {
	for in, want := range map[string]string{"=HYPERLINK(1)": "'=HYPERLINK(1)", "@x": "'@x", "-1.5": "-1.5", "+": "'+", "Binance": "Binance", "": ""} {
		if got := SafeCell(in); got != want {
			t.Errorf("SafeCell(%q) = %q", in, got)
		}
	}
	for in, want := range map[[2]any]string{{"7000000000000000000", 18}: "7.0", {"1500000", 6}: "1.5", {"123", 18}: "0.000000000000000123", {"5", 0}: "5.0"} {
		if got, _ := Scale(in[0].(string), in[1].(int)); got != want {
			t.Errorf("Scale(%v) = %q", in, got)
		}
	}
}

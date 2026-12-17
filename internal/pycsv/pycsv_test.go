package pycsv

import "testing"

// Expected strings are Python's repr() of the same floats.
func TestPyFloat(t *testing.T) {
	cases := []struct {
		x    float64
		want string
	}{
		{0.0, "0.0"},
		{1.0, "1.0"},
		{0.1, "0.1"},
		{1e-05, "1e-05"},
		{0.0001, "0.0001"},
		{1e+16, "1e+16"},
		{1000000000000000.0, "1000000000000000.0"},
		{123456789012345.67, "123456789012345.67"},
		{1.5e-07, "1.5e-07"},
		{0.7001234567890123, "0.7001234567890123"},
		{1000000.0, "1000000.0"},
		{2.5, "2.5"},
		{-3.75, "-3.75"},
		{0.1, "0.1"},
		{0.30000000000000004, "0.30000000000000004"},
		{1e+22, "1e+22"},
		{5e-324, "5e-324"},
		{1.7976931348623157e+308, "1.7976931348623157e+308"},
	}
	for _, c := range cases {
		if got := PyFloat(c.x); got != c.want {
			t.Errorf("PyFloat(%v) = %q, want %q", c.x, got, c.want)
		}
	}
}

func TestCellQuoting(t *testing.T) {
	for in, want := range map[string]string{"a": "a", "a,b": "\"a,b\"", "say \"hi\"": "\"say \"\"hi\"\"\"", "x\ny": "\"x\ny\"", "": ""} {
		if got := field(in); got != want {
			t.Errorf("field(%q) = %q, want %q", in, got, want)
		}
	}
}

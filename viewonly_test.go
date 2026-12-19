package main

import "testing"

func TestParseLaunchArgs(t *testing.T) {
	for _, c := range []struct {
		args []string
		view bool
		file string
		bad  bool
	}{
		{nil, false, "", false},
		{[]string{"case.json"}, false, "case.json", false},
		{[]string{"--view-only", "case.json"}, true, "case.json", false},
		{[]string{"case.json", "--read-only"}, true, "case.json", false},
		{[]string{"--view-only"}, true, "", false},
		{[]string{"--edit"}, false, "", true},
		{[]string{"a.json", "b.json"}, false, "", true},
	} {
		v, f, err := parseLaunchArgs(c.args)
		if (err != nil) != c.bad || (!c.bad && (v != c.view || f != c.file)) {
			t.Errorf("%v: got %v %q %v", c.args, v, f, err)
		}
	}
}

func TestSameKey(t *testing.T) {
	a := &App{}
	usdt, hex := "TR7NHqjeKQxGTCi8q8ZY4pL8otSzgjLj6t", "0xa614f803b6fd780986a42c78ec9c7f77e6ded13c"
	if a.SameKey(hex) != usdt || a.SameKey(usdt) != hex {
		t.Fatal("same key: wrong mirror")
	}
	if a.SameKey("0xZZ14f803b6fd780986a42c78ec9c7f77e6ded13c") != "" || a.SameKey("bc1qxyz") != "" {
		t.Fatal("same key: a mirror for an invalid address")
	}
}

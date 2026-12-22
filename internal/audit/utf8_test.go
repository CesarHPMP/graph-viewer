package audit

import (
	"os"
	"strings"
	"testing"
)

// latin1 is "petição.csv" as an old archive names it. Go 1.24, which releases
// use, writes such text in one way and, once read, in another.
const latin1 = "peti\xe7\xe3o.csv"

func TestTextNotUTF8Verifies(t *testing.T) {
	dir := t.TempDir()
	l, err := Create(dir, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	l.Add("start", map[string]any{"path": latin1, "files": []string{latin1}, "rows": [][]string{{latin1}}, "by": map[string]any{latin1: []any{latin1}}})
	l.Attach(latin1, []byte("x"), map[string]any{"entity": "a"})
	l.Close(nil)
	if r, err := Verify(dir); err != nil || !r.OK() {
		t.Fatalf("%v %v", err, r.Problems)
	}
}

// An entry as v0.53.0 wrote it with Go 1.24.4: hashed with the escape \ufffd,
// which the parsed entry no longer has.
func TestLogWrittenBeforeTheFixVerifies(t *testing.T) {
	const line = `{"seq":1,"time":"2026-12-22T10:00:00Z","kind":"file opened","data":{"name":"peti\ufffd\ufffdo.csv"},"prev":"` + Genesis + `","hash":"HASH"}`
	const hash = "d71f197ba9b4e3421fb740706ad5562ed64ae4001863beb9062d191ba9679576"
	check := func(line string) Report {
		dir := t.TempDir()
		os.WriteFile(dir+"/"+FileName, []byte(line+"\n"), 0o644)
		r, err := Verify(dir)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	good := strings.Replace(line, "HASH", hash, 1)
	if r := check(good); !r.OK() {
		t.Error(r.Problems)
	}
	for _, changed := range []string{
		strings.Replace(good, "peti", "Peti", 1),
		strings.Replace(good, `\ufffd`, "\ufffd", 1), // same text once read, other bytes
		strings.Replace(good, `,"hash"`, `, "hash"`, 1),
		good + " ",
	} {
		if check(changed).OK() {
			t.Error("a changed line verified: " + changed)
		}
	}
}

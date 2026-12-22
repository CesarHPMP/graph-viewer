package main

import (
	"context"
	"os"
	"strings"
	"testing"
)

// A step the case log did not take is reported, whoever logs it: here the
// log's folder can't be made, as on a full disk.
func TestStepNotLoggedIsReported(t *testing.T) {
	tempHome(t)
	var told []string
	a := &App{ctx: context.Background(), logFailed: func(why string) { told = append(told, why) }}
	defer a.closeCaseLogs()
	if _, err := a.LogStep("good", "quesito", nil); err != nil || len(told) != 0 {
		t.Fatalf("a written step: %v, told %v", err, told)
	}
	if err := os.WriteFile(caseDir("bad"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := a.LogStep("bad", "quesito", nil); err == nil {
		t.Error("no error returned")
	}
	a.WatchAdd("bad", "bc1qq2euq8pw950klpjcawuy4uj39ym43hs6cfsegq", "") // logs its own step
	if len(told) != 2 || !strings.HasPrefix(told[0], "quesito (") || !strings.HasPrefix(told[1], "watch added (") {
		t.Errorf("told %q", told)
	}
}

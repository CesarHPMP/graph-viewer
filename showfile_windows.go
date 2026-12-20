package main

import (
	"os/exec"
	"syscall"
)

// selectInFolder shows the folder holding p in Explorer, with p selected.
// Explorer parses its own command line, so the path is quoted by hand: Go's
// quoting of the whole "/select,…" argument breaks paths with spaces.
func selectInFolder(p string) error {
	cmd := exec.Command("explorer")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer /select,"` + p + `"`}
	return cmd.Start()
}

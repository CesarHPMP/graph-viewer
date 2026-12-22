package main

import (
	"encoding/csv"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// The cross-case index says whether an address in this graph turned up in
// another case's crawls. Because of case secrecy (segredo de justiça) it is
// off until the examiner adds a case folder, reads only those folders, stays
// on this computer, leaves hubs out, and logs every change and lookup in the
// case log.

type crossCase struct {
	Folders []string `json:"folders"`
}

func crossCasePath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".graph-viewer", "cross-case.json")
}

func loadCrossCase() crossCase {
	s := crossCase{Folders: []string{}}
	if b, err := os.ReadFile(crossCasePath()); err == nil {
		json.Unmarshal(b, &s)
	}
	return s
}

// saveCrossCase logs a folder change by the folder count only: the path, or
// a hash of it that could be guessed, would tell this case's readers which
// other cases exist.
func (a *App) saveCrossCase(caseID string, s crossCase, step string) ([]string, error) {
	b, _ := json.MarshalIndent(s, "", "  ")
	a.LogStep(caseID, step, map[string]any{"folders": len(s.Folders)})
	return s.Folders, os.WriteFile(crossCasePath(), b, 0o600)
}

// CrossCaseFolders lists the case folders in the index; none means it is off.
func (a *App) CrossCaseFolders() []string { return loadCrossCase().Folders }

// CrossCaseAdd asks for a case folder and adds it to the index.
func (a *App) CrossCaseAdd(caseID string) ([]string, error) {
	if err := a.writable(); err != nil {
		return nil, err
	}
	s := loadCrossCase()
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "Add a case folder to the cross-case index"})
	if err != nil || dir == "" || slices.Contains(s.Folders, dir) {
		return s.Folders, err
	}
	s.Folders = append(s.Folders, dir)
	return a.saveCrossCase(caseID, s, "cross-case folder added")
}

// CrossCaseRemove takes a case folder out of the index.
func (a *App) CrossCaseRemove(caseID, dir string) ([]string, error) {
	if err := a.writable(); err != nil {
		return nil, err
	}
	s := loadCrossCase()
	s.Folders = slices.DeleteFunc(s.Folders, func(f string) bool { return f == dir })
	return a.saveCrossCase(caseID, s, "cross-case folder removed")
}

// CrossCaseHit is one nodes CSV that lists an address.
type CrossCaseHit struct {
	Folder string `json:"folder"`
	File   string `json:"file"`
}

// CrossCaseLookup returns, for each of addrs that a nodes CSV under an
// indexed folder lists as other than a hub, the files that list it. Files
// this graph came from (under skipDirs or the case logs' folder, or with a
// SHA-256 in skipHashes) are this case, not another, so they are skipped.
func (a *App) CrossCaseLookup(caseID string, addrs, skipDirs, skipHashes []string) map[string][]CrossCaseHit {
	skipDirs = append(skipDirs, caseDir(""))
	under := func(p string) bool {
		for _, d := range skipDirs {
			rel, err := filepath.Rel(d, p)
			if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return true
			}
		}
		return false
	}
	opened := func(p string) bool {
		sum, _, _ := audit.HashFile(p)
		return slices.Contains(skipHashes, sum)
	}
	want := map[string]string{} // normalised -> as asked
	for _, v := range addrs {
		want[normAddr(v)] = v
	}
	out := map[string][]CrossCaseHit{}
	folders := loadCrossCase().Folders
	for _, dir := range folders {
		filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".csv") || under(p) {
				return nil
			}
			xs := nodeAddresses(p)
			if len(xs) == 0 || len(skipHashes) > 0 && opened(p) {
				return nil
			}
			for _, x := range xs {
				if v, ok := want[normAddr(x)]; ok {
					out[v] = append(out[v], CrossCaseHit{dir, p})
				}
			}
			return nil
		})
	}
	found := slices.Sorted(maps.Keys(out))
	a.LogStep(caseID, "cross-case lookup", map[string]any{"addresses": len(addrs), "folders": len(folders), "found": found})
	return out
}

// normAddr compares EVM addresses without their checksum case.
func normAddr(v string) string {
	if strings.HasPrefix(v, "0x") {
		return strings.ToLower(v)
	}
	return v
}

// nodeAddresses reads the addresses of a crawl's nodes CSV, hubs left out;
// any other file gives none.
func nodeAddresses(p string) []string {
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	head, err := r.Read()
	ai, ri := slices.Index(head, "address"), slices.Index(head, "role")
	if err != nil || ai < 0 || ri < 0 {
		return nil
	}
	var out []string
	for row, err := r.Read(); err == nil; row, err = r.Read() {
		if len(row) > max(ai, ri) && row[ri] != "HUB_TERMINAL" {
			out = append(out, row[ai])
		}
	}
	return out
}

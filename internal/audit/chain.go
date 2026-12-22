package audit

import (
	"context"
	"os"
	"path/filepath"
)

// A case's log is a chain of segments, one per app session that worked on
// the case, each in <case folder>/<session start>/. A segment's start entry
// names the segment before it and that segment's final hash, so a segment
// removed, changed or moved later breaks the chain.

// Segments lists the segment folders of a case folder, oldest first.
func Segments(caseDir string) []string {
	ents, _ := os.ReadDir(caseDir) // sorted by name, and names are start times
	var out []string
	for _, e := range ents {
		if d := filepath.Join(caseDir, e.Name()); e.IsDir() && fileExists(filepath.Join(d, FileName)) {
			out = append(out, d)
		}
	}
	return out
}

// Link describes a case's latest segment for the start entry of the next
// one: its folder name, final hash and whether it was closed (an app that
// died leaves no closing entry). It is nil for a case with no segment yet.
func Link(caseDir string) map[string]any {
	s := Segments(caseDir)
	if len(s) == 0 {
		return nil
	}
	last := s[len(s)-1]
	es, _ := ReadEntries(filepath.Join(last, FileName))
	m := map[string]any{"previous_segment": filepath.Base(last), "previous_final_hash": Genesis, "previous_closed": false}
	if n := len(es); n > 0 {
		m["previous_final_hash"], m["previous_closed"] = es[n-1].Hash, es[n-1].Kind == "end"
	}
	return m
}

// CheckCase is Check for every segment of a case folder and the links
// between them, and returns all their entries in order. A log folder or
// file is checked as one segment.
func CheckCase(ctx context.Context, dir string, online bool) (Report, []Entry, error) {
	segs := Segments(dir)
	if fileExists(logFile(dir)) || len(segs) == 0 {
		r, err := Check(ctx, dir, online)
		if err != nil {
			return r, nil, err
		}
		es, err := ReadEntries(r.Path)
		return r, es, err
	}
	all := Report{Path: dir, Head: Genesis}
	var es []Entry
	var prevName, prevHead any // the first segment follows none
	for _, s := range segs {
		r, err := Check(ctx, s, online)
		if err != nil {
			return all, nil, err
		}
		e, err := ReadEntries(r.Path)
		if err != nil {
			return all, nil, err
		}
		name := filepath.Base(s)
		if len(e) == 0 || e[0].Data["previous_segment"] != prevName || e[0].Data["previous_final_hash"] != prevHead {
			all.Problems = append(all.Problems, Problem{1, name + ": does not follow the segment before it (a segment was removed, changed or moved)"})
		}
		for _, p := range r.Problems {
			all.Problems = append(all.Problems, Problem{p.Line, name + ": " + p.What})
		}
		for _, n := range r.Notes {
			all.Notes = append(all.Notes, name+": "+n)
		}
		for _, t := range r.Timestamps {
			t.File = filepath.Join(name, t.File)
			all.Timestamps = append(all.Timestamps, t)
		}
		all.Entries += r.Entries
		all.Responses += r.Responses
		all.Evidence += r.Evidence
		all.Files += r.Files
		all.Unmatched += r.Unmatched
		all.Head, all.Closed = r.Head, r.Closed
		es = append(es, e...)
		prevName, prevHead = name, r.Head
	}
	all.Notes = append(all.Notes, "session logs written before version 0.44 are not part of this chain; add them to a package by hand if needed")
	return all, es, nil
}

// Dir is the folder of the log or case that was checked.
func (r Report) Dir() string {
	if st, err := os.Stat(r.Path); err == nil && st.IsDir() {
		return r.Path
	}
	return filepath.Dir(r.Path)
}

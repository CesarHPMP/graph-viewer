package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/CesarHPMP/graph-viewer/internal/osint"
	"github.com/CesarHPMP/graph-viewer/internal/tags"
)

// The tag library is loaded once (a few seconds for GraphSense's 500,000
// tags) and reloaded after it changes.
var (
	libMu  sync.Mutex
	libVal *tags.Library
)

func library() (*tags.Library, error) {
	libMu.Lock()
	defer libMu.Unlock()
	if libVal != nil {
		return libVal, nil
	}
	l, err := tags.Load(tags.DefaultDir())
	if err != nil {
		return nil, err
	}
	libVal = l
	return l, nil
}

func libraryChanged() {
	libMu.Lock()
	libVal = nil
	libMu.Unlock()
}

// TagsInfo describes the tag library.
type TagsInfo struct {
	Dir        string         `json:"dir"`
	Packs      []tags.Pack    `json:"packs"`
	Addresses  int            `json:"addresses"`
	GraphSense *tags.Manifest `json:"graphsense"`
	Errors     []string       `json:"errors"`
}

// TagsStatus loads the library and describes it.
func (a *App) TagsStatus() (TagsInfo, error) {
	l, err := library()
	if err != nil {
		return TagsInfo{}, err
	}
	return TagsInfo{Dir: l.Dir, Packs: l.Packs, Addresses: l.Addresses(), GraphSense: tags.ReadManifest(l.Dir), Errors: l.Errors}, nil
}

// LocalFound is what the local checks found: tags from the library and
// entries on the saved OFAC sanctions list, with that list's date and
// SHA-256 ("" when no list has been saved yet).
type LocalFound struct {
	Tags            map[string][]tags.Tag       `json:"tags"`
	Sanctions       map[string][]osint.Sanction `json:"sanctions"`
	SanctionsAsOf   string                      `json:"sanctions_as_of"`
	SanctionsSHA256 string                      `json:"sanctions_sha256"`
}

// The saved sanctions list, parsed once per version of the file.
var (
	sdnMu    sync.Mutex
	sdnSaved time.Time
	sdnVal   map[string][]osint.Sanction
	sdnSum   string
)

// LocalMatch checks values against the tag library and the sanctions list
// saved by the last OSINT run. Nothing leaves the computer.
func (a *App) LocalMatch(values []string) (LocalFound, error) {
	f := LocalFound{Tags: map[string][]tags.Tag{}, Sanctions: map[string][]osint.Sanction{}}
	l, err := library()
	if err != nil {
		return f, err
	}
	for _, v := range values {
		if ts := l.Lookup(v); len(ts) > 0 {
			f.Tags[v] = ts
		}
	}
	st, err := os.Stat(osint.OFACCache())
	if err != nil {
		return f, nil // no list saved yet
	}
	sdnMu.Lock()
	defer sdnMu.Unlock()
	if !st.ModTime().Equal(sdnSaved) {
		data, err := os.ReadFile(osint.OFACCache())
		if err != nil {
			return f, err
		}
		if sdnVal, _, err = osint.ParseSDN(data); err != nil {
			return f, err
		}
		sum := sha256.Sum256(data)
		sdnSaved, sdnSum = st.ModTime(), hex.EncodeToString(sum[:])
	}
	f.SanctionsAsOf, f.SanctionsSHA256 = sdnSaved.UTC().Format(time.RFC3339), sdnSum
	for _, v := range values {
		k := v
		if strings.HasPrefix(k, "0x") {
			k = strings.ToLower(k)
		}
		if s := sdnVal[k]; len(s) > 0 {
			f.Sanctions[v] = s
		}
	}
	return f, nil
}

// TagsUpdate downloads GraphSense's public packs, pinned to its latest
// commit, and records the download in the case log.
func (a *App) TagsUpdate(caseID string) (TagsInfo, error) {
	if err := a.writable(); err != nil {
		return TagsInfo{}, err
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	m, err := tags.Update(ctx, tags.DefaultDir(), nil, func(f string, args ...any) {
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, "tags-progress", fmt.Sprintf(f, args...))
		}
	})
	if err != nil {
		return TagsInfo{}, err
	}
	libraryChanged()
	a.LogStep(caseID, "tag library updated", map[string]any{"source": "https://github.com/" + m.Repo, "commit": m.Commit, "files": len(m.Files), "tags": m.TotalTags, "file_sha256": m.Files})
	return a.TagsStatus()
}

// TagsOpenSanctions downloads OpenSanctions' crypto wallet lists into the
// library, on the user's request only (their licence is non-commercial).
func (a *App) TagsOpenSanctions(caseID string) (TagsInfo, error) {
	if err := a.writable(); err != nil {
		return TagsInfo{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	ps, err := tags.UpdateOpenSanctions(ctx, tags.DefaultDir(), nil, time.Now().UTC())
	libraryChanged()
	for _, p := range ps {
		a.LogStep(caseID, "tag library updated", map[string]any{"source": "OpenSanctions", "title": p.Title, "file": p.File, "sha256": p.SHA256, "tags": p.Tags, "licence": tags.OpenSanctionsLicence})
	}
	if err != nil {
		return TagsInfo{}, err
	}
	return a.TagsStatus()
}

// TagsImport adds a TagPack someone gave you to the library.
func (a *App) TagsImport(caseID, name, content string) (tags.Pack, error) {
	if err := a.writable(); err != nil {
		return tags.Pack{}, err
	}
	path, p, err := tags.Import(tags.DefaultDir(), name, []byte(content))
	if err != nil {
		return tags.Pack{}, err
	}
	libraryChanged()
	a.LogStep(caseID, "tag file imported", map[string]any{"file": name, "saved_as": path, "sha256": p.SHA256, "title": p.Title, "creator": p.Creator, "tags": p.Tags})
	p.File = path
	return p, nil
}

// TagsWritten says where a new tag file went.
type TagsWritten struct {
	Path    string `json:"path"`
	SHA256  string `json:"sha256"`
	Content string `json:"content"`
	Tags    int    `json:"tags"`
}

// TagsWrite saves the examiner's own tags as a TagPack in the library.
func (a *App) TagsWrite(caseID string, h tags.Header, ts []tags.NewTag) (TagsWritten, error) {
	if err := a.writable(); err != nil {
		return TagsWritten{}, err
	}
	path, sum, err := tags.Write(tags.DefaultDir(), h, ts, time.Now())
	if err != nil {
		return TagsWritten{}, err
	}
	libraryChanged()
	b, _ := os.ReadFile(path)
	_, parsed, _ := tags.ParsePack(b, path)
	a.LogStep(caseID, "tag file written", map[string]any{"path": path, "sha256": sum, "title": h.Title, "creator": h.Creator, "source": h.Source, "confidence": h.Confidence, "tags": len(parsed)})
	return TagsWritten{Path: path, SHA256: sum, Content: string(b), Tags: len(parsed)}, nil
}

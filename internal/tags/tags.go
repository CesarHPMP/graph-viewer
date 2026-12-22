// Package tags keeps a local library of attribution tags: who an address
// belongs to, according to whom, when and on what evidence.
//
// Tags are stored as GraphSense TagPacks (YAML), so packs written here can be
// shared with colleagues or contributed to GraphSense, and GraphSense's public
// packs (github.com/graphsense/graphsense-tagpacks, MIT) can be downloaded
// into the library. Lookups are local: no address leaves the computer.
package tags

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"gopkg.in/yaml.v3"
)

// Tag is one attribution of one address.
type Tag struct {
	Address    string `json:"address"`
	Currency   string `json:"currency,omitempty"`
	Label      string `json:"label"`
	Category   string `json:"category,omitempty"`
	Actor      string `json:"actor,omitempty"`
	Abuse      string `json:"abuse,omitempty"`
	Source     string `json:"source,omitempty"`
	Confidence string `json:"confidence,omitempty"`
	Creator    string `json:"creator,omitempty"`
	LastMod    string `json:"lastmod,omitempty"`
	Context    string `json:"context,omitempty"`
	Pack       string `json:"pack"`
	PackFile   string `json:"pack_file"`
}

// Pack describes one TagPack file in the library.
type Pack struct {
	Title   string `json:"title"`
	Creator string `json:"creator"`
	File    string `json:"file"`
	SHA256  string `json:"sha256"`
	Tags    int    `json:"tags"`
	Origin  string `json:"origin"` // graphsense, mine or imported
}

// Library is every pack under a folder, indexed by address.
type Library struct {
	Dir    string
	Packs  []Pack
	Errors []string
	by     map[string][]Tag
}

// DefaultDir is ~/.graph-viewer/tags.
func DefaultDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".graph-viewer", "tags")
}

// Key normalises an address for lookup: Ethereum-style hex addresses are
// case-insensitive; Bitcoin base58 and Tron addresses are not.
func Key(addr string) string {
	a := strings.TrimSpace(addr)
	if strings.HasPrefix(a, "0x") || strings.HasPrefix(a, "0X") || strings.HasPrefix(strings.ToLower(a), "bc1") || strings.HasPrefix(strings.ToLower(a), "ltc1") {
		return strings.ToLower(a)
	}
	return a
}

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case time.Time:
		return x.Format("2006-01-02")
	case []any:
		var p []string
		for _, e := range x {
			if s := str(e); s != "" {
				p = append(p, s)
			}
		}
		return strings.Join(p, ", ")
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}

// ParsePack reads one TagPack. file names the pack in the tags it returns.
func ParsePack(data []byte, file string) (Pack, []Tag, error) {
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return Pack{}, nil, fmt.Errorf("%s: not a TagPack: %v", file, err)
	}
	raw, ok := doc["tags"].([]any)
	if !ok {
		return Pack{}, nil, fmt.Errorf("%s: not a TagPack: no tags list", file)
	}
	sum := sha256.Sum256(data)
	p := Pack{Title: str(doc["title"]), Creator: str(doc["creator"]), File: file, SHA256: hex.EncodeToString(sum[:])}
	if p.Title == "" {
		p.Title = strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	}
	var out []Tag
	for _, r := range raw {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		get := func(k string) string {
			if v := str(m[k]); v != "" {
				return v
			}
			return str(doc[k])
		}
		addr := str(m["address"])
		if addr == "" {
			continue
		}
		t := Tag{Address: addr, Currency: get("currency"), Label: get("label"), Category: get("category"), Actor: get("actor"),
			Abuse: get("abuse"), Source: get("source"), Confidence: get("confidence"), Creator: get("creator"),
			LastMod: get("lastmod"), Context: get("context"), Pack: p.Title, PackFile: file}
		if t.Currency == "" {
			t.Currency = get("network")
		}
		if t.Label == "" {
			t.Label = t.Actor
		}
		if t.Label == "" && t.Category == "" {
			continue
		}
		if t.Category == "black_list" && t.LastMod != "" { // a copy of a list that changes
			t.Label += " as of " + t.LastMod
		}
		out = append(out, t)
	}
	p.Tags = len(out)
	return p, out, nil
}

// Load reads every .yaml/.yml pack under dir. A missing folder is an empty
// library. Broken packs are listed in Errors and skipped.
func Load(dir string) (*Library, error) {
	l := &Library{Dir: dir, Packs: []Pack{}, by: map[string][]Tag{}}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return filepath.SkipAll
			}
			return err
		}
		ext := strings.ToLower(filepath.Ext(path))
		if d.IsDir() || (ext != ".yaml" && ext != ".yml") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			l.Errors = append(l.Errors, err.Error())
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		p, ts, err := ParsePack(data, filepath.ToSlash(rel))
		if err != nil {
			l.Errors = append(l.Errors, err.Error())
			return nil
		}
		p.Origin = strings.SplitN(filepath.ToSlash(rel), "/", 2)[0]
		if !strings.Contains(filepath.ToSlash(rel), "/") {
			p.Origin = "imported"
		}
		l.Packs = append(l.Packs, p)
		for _, t := range ts {
			k := Key(t.Address)
			l.by[k] = append(l.by[k], t)
		}
		return nil
	})
	sort.Slice(l.Packs, func(i, j int) bool { return l.Packs[i].File < l.Packs[j].File })
	for _, ts := range l.by {
		sort.SliceStable(ts, func(i, j int) bool { return rank(ts[i]) < rank(ts[j]) })
	}
	return l, err
}

// Lookup returns the tags for an address, the library's own packs first.
func (l *Library) Lookup(addr string) []Tag {
	return l.by[Key(addr)]
}

func rank(t Tag) int {
	switch {
	case t.Category == "black_list": // says what happened to an address, not whose it is
		return 3
	case strings.HasPrefix(t.PackFile, "mine/"):
		return 0
	case strings.HasPrefix(t.PackFile, "graphsense/"):
		return 2
	}
	return 1
}

// Addresses is the number of distinct tagged addresses.
func (l *Library) Addresses() int { return len(l.by) }

// Summary is a short label for a set of tags, e.g. "binance.com (exchange)".
func Summary(ts []Tag) string {
	if len(ts) == 0 {
		return ""
	}
	t := ts[0]
	s := t.Label
	if t.Category != "" && !strings.EqualFold(t.Category, t.Label) {
		s += " (" + t.Category + ")"
	}
	if n := len(ts) - 1; n > 0 {
		s += fmt.Sprintf(" +%d more", n)
	}
	return s
}

// ---- writing packs -----------------------------------------------------------

// Header is what a new pack says about itself and, by default, its tags.
type Header struct {
	Title       string `json:"title"`
	Creator     string `json:"creator"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Confidence  string `json:"confidence"`
	Category    string `json:"category"`
	Abuse       string `json:"abuse"`
}

// NewTag is one address to write into a pack.
type NewTag struct {
	Address  string `json:"address"`
	Currency string `json:"currency"`
	Label    string `json:"label"`
	Category string `json:"category"`
	Source   string `json:"source"`
	Context  string `json:"context"`
}

var safeName = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// Write saves a pack as dir/mine/<title>.yaml (never overwriting another pack)
// and returns its path and SHA-256.
func Write(dir string, h Header, ts []NewTag, now time.Time) (string, string, error) {
	if strings.TrimSpace(h.Title) == "" || strings.TrimSpace(h.Creator) == "" {
		return "", "", errors.New("a tag file needs a title and the name of who made it")
	}
	if len(ts) == 0 {
		return "", "", errors.New("no addresses to tag")
	}
	data, err := Marshal(h, ts, now)
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(filepath.Join(dir, "mine"), 0o755); err != nil {
		return "", "", err
	}
	base := strings.Trim(safeName.ReplaceAllString(h.Title, "_"), "_.")
	if base == "" {
		base = "tags"
	}
	path := filepath.Join(dir, "mine", base+".yaml")
	for i := 2; ; i++ {
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			break
		}
		path = filepath.Join(dir, "mine", fmt.Sprintf("%s_%d.yaml", base, i))
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", "", err
	}
	sum := sha256.Sum256(data)
	return path, hex.EncodeToString(sum[:]), nil
}

// Marshal renders a pack in TagPack YAML.
func Marshal(h Header, ts []NewTag, now time.Time) ([]byte, error) {
	node := func(k, v string, m *yaml.Node) {
		if strings.TrimSpace(v) == "" {
			return
		}
		m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: k}, &yaml.Node{Kind: yaml.ScalarNode, Value: strings.TrimSpace(v), Style: quoteIfNeeded(v)})
	}
	root := &yaml.Node{Kind: yaml.MappingNode}
	node("title", h.Title, root)
	node("creator", h.Creator, root)
	node("description", h.Description, root)
	node("confidence", h.Confidence, root)
	node("category", h.Category, root)
	node("abuse", h.Abuse, root)
	node("source", h.Source, root)
	node("lastmod", now.Format("2006-01-02"), root)
	list := &yaml.Node{Kind: yaml.SequenceNode}
	for _, t := range ts {
		if strings.TrimSpace(t.Address) == "" || (strings.TrimSpace(t.Label) == "" && strings.TrimSpace(t.Category) == "") {
			continue
		}
		m := &yaml.Node{Kind: yaml.MappingNode}
		m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "address"}, &yaml.Node{Kind: yaml.ScalarNode, Value: strings.TrimSpace(t.Address), Style: yaml.SingleQuotedStyle})
		node("currency", strings.ToUpper(t.Currency), m)
		node("label", t.Label, m)
		if !strings.EqualFold(t.Category, h.Category) {
			node("category", t.Category, m)
		}
		if t.Source != h.Source {
			node("source", t.Source, m)
		}
		node("context", t.Context, m)
		list.Content = append(list.Content, m)
	}
	if len(list.Content) == 0 {
		return nil, errors.New("no address has a label or category")
	}
	root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "tags"}, list)
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Addresses like 0x… and numbers-only values must stay strings in YAML.
func quoteIfNeeded(v string) yaml.Style {
	var x any
	if err := yaml.Unmarshal([]byte(v), &x); err != nil {
		return yaml.SingleQuotedStyle
	}
	if _, ok := x.(string); ok && x.(string) == v {
		return 0
	}
	return yaml.SingleQuotedStyle
}

// Import copies a pack file into the library after checking it parses.
func Import(dir, name string, data []byte) (string, Pack, error) {
	p, _, err := ParsePack(data, name)
	if err != nil {
		return "", Pack{}, err
	}
	if p.Tags == 0 {
		return "", Pack{}, fmt.Errorf("%s has no usable tags", name)
	}
	if err := os.MkdirAll(filepath.Join(dir, "imported"), 0o755); err != nil {
		return "", Pack{}, err
	}
	base := strings.Trim(safeName.ReplaceAllString(strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)), "_"), "_.")
	if base == "" {
		base = "pack"
	}
	path := filepath.Join(dir, "imported", base+".yaml")
	for i := 2; ; i++ {
		old, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if bytes.Equal(old, data) {
			return path, p, nil
		}
		path = filepath.Join(dir, "imported", fmt.Sprintf("%s_%d.yaml", base, i))
	}
	return path, p, os.WriteFile(path, data, 0o644)
}

// ---- GraphSense public packs -------------------------------------------------

// GraphSense repository and where its files are fetched from.
var (
	GSRepo = "graphsense/graphsense-tagpacks"
	GSAPI  = "https://api.github.com/repos/"
	GSRaw  = "https://raw.githubusercontent.com/"
)

// Manifest records exactly which GraphSense files the library holds.
type Manifest struct {
	Repo      string            `json:"repo"`
	Commit    string            `json:"commit"`
	Fetched   string            `json:"fetched"`
	Files     map[string]string `json:"files"` // name -> sha256
	TotalTags int               `json:"total_tags"`
}

// downloader returns a GET with the shared retries, for public files.
func downloader(ctx context.Context, rt http.RoundTripper) func(string) ([]byte, error) {
	hc := &http.Client{Timeout: 120 * time.Second, Transport: rt}
	return func(url string) ([]byte, error) {
		b, status, err := crawl.Fetch(ctx, hc, func() (*http.Request, error) {
			req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
			if err == nil {
				req.Header.Set("User-Agent", "graph-viewer")
			}
			return req, err
		}, nil, nil, crawl.Log{Out: io.Discard, Err: io.Discard})
		if err == nil && status != 200 {
			err = fmt.Errorf("%s: HTTP %d", url, status)
		}
		return b, err
	}
}

// Update downloads GraphSense's public packs into dir/graphsense, pinned to
// the repository's current commit, and writes manifest.json. logf reports
// progress.
func Update(ctx context.Context, dir string, rt http.RoundTripper, logf func(string, ...any)) (*Manifest, error) {
	get := downloader(ctx, rt)
	var commit struct {
		SHA string `json:"sha"`
	}
	b, err := get(GSAPI + GSRepo + "/commits/HEAD")
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &commit); err != nil || commit.SHA == "" {
		return nil, fmt.Errorf("could not read GraphSense's latest commit")
	}
	var list []struct {
		Name string `json:"name"`
		Type string `json:"type"`
		Size int    `json:"size"`
	}
	b, err = get(GSAPI + GSRepo + "/contents/packs?ref=" + commit.SHA)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, fmt.Errorf("could not read GraphSense's pack list: %v", err)
	}
	tmp := filepath.Join(dir, ".graphsense-new")
	os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return nil, err
	}
	m := &Manifest{Repo: GSRepo, Commit: commit.SHA, Fetched: time.Now().UTC().Format(time.RFC3339), Files: map[string]string{}}
	n := 0
	for _, f := range list {
		ext := strings.ToLower(filepath.Ext(f.Name))
		if f.Type != "file" || (ext != ".yaml" && ext != ".yml") {
			continue
		}
		n++
		data, err := get(GSRaw + GSRepo + "/" + commit.SHA + "/packs/" + f.Name)
		if err != nil {
			os.RemoveAll(tmp)
			return nil, err
		}
		p, _, err := ParsePack(data, f.Name)
		if err != nil {
			logf("  [!] skipped %s: %v", f.Name, err)
			continue
		}
		if err := os.WriteFile(filepath.Join(tmp, f.Name), data, 0o644); err != nil {
			os.RemoveAll(tmp)
			return nil, err
		}
		m.Files[f.Name] = p.SHA256
		m.TotalTags += p.Tags
		if n%10 == 0 {
			logf("[tags] %d packs downloaded", n)
		}
	}
	mb, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(filepath.Join(tmp, "manifest.json"), mb, 0o644); err != nil {
		os.RemoveAll(tmp)
		return nil, err
	}
	final := filepath.Join(dir, "graphsense")
	os.RemoveAll(final)
	if err := os.Rename(tmp, final); err != nil {
		return nil, err
	}
	logf("[tags] GraphSense packs at commit %s: %d files, %d tags", commit.SHA[:12], len(m.Files), m.TotalTags)
	return m, nil
}

// ReadManifest returns the GraphSense manifest, or nil when there is none.
func ReadManifest(dir string) *Manifest {
	b, err := os.ReadFile(filepath.Join(dir, "graphsense", "manifest.json"))
	if err != nil {
		return nil
	}
	var m Manifest
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return &m
}

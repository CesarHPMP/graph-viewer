package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
	"github.com/CesarHPMP/graph-viewer/internal/casepkg"
	"github.com/CesarHPMP/graph-viewer/internal/crawl"
	"github.com/CesarHPMP/graph-viewer/internal/job"
	"github.com/CesarHPMP/graph-viewer/internal/tron"
)

// App holds what the page can call through the Wails bindings.
type App struct {
	ctx context.Context

	mu     sync.Mutex
	cancel context.CancelFunc // the running crawl, if any

	viewOnly  bool            // started with --view-only
	startFile string          // file given on the command line
	opened    *casepkg.Opened // case package given on the command line, once unpacked

	cmu     sync.Mutex
	clogs   map[string]*audit.Log // each case's segment for this session, started on first use
	session string                // this session's start, naming its segments

	logFailed func(why string) // tells the page that a step is not in the case log
}

func NewApp() *App { return &App{} }

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.logFailed = func(why string) { runtime.EventsEmit(ctx, "caselog:error", why) }
}

func (a *App) shutdown(context.Context) {
	a.StopCrawl()
	a.closeCaseLogs()
}

// RunsDir is where crawl results are saved (~/.graph-viewer/runs).
func (a *App) RunsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".graph-viewer", "runs"), nil
}

// NewRunDir creates a fresh folder for one crawl and returns its path.
func (a *App) NewRunDir(chain string) (string, error) {
	if chain != "eth" && chain != "btc" && chain != "tron" && chain != "osint" && chain != "bridge" && chain != "ptax" && chain != "bcb" {
		return "", fmt.Errorf("unknown chain %q", chain)
	}
	base, err := a.RunsDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, chain+"-"+time.Now().UTC().Format("2006-01-02T15-04-05"))
	for i := 2; ; i++ {
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			break
		}
		dir = filepath.Join(base, fmt.Sprintf("%s-%s-%d", chain, time.Now().UTC().Format("2006-01-02T15-04-05"), i))
	}
	return dir, os.MkdirAll(dir, 0o755)
}

// ReadTextFile returns a file's contents (crawl results, resume files).
func (a *App) ReadTextFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	return string(b), err
}

// WriteTextFile writes a file inside the runs folder, creating its folder
// (labels.csv for a crawl). The page can't write anywhere else.
func (a *App) WriteTextFile(path, content string) error {
	if err := a.writable(); err != nil {
		return err
	}
	runs, err := a.RunsDir()
	if err != nil {
		return err
	}
	if rel, err := filepath.Rel(runs, filepath.Clean(path)); err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("%s is outside the runs folder", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

// SaveFile asks where to save an export and writes it. It returns the path,
// or "" when the user cancels.
func (a *App) SaveFile(caseID, filename, dataBase64 string) (string, error) {
	data, err := base64.StdEncoding.DecodeString(dataBase64)
	if err != nil {
		return "", err
	}
	home, _ := os.UserHomeDir()
	dir := home
	if d := filepath.Join(home, "Downloads"); isDir(d) {
		dir = d
	}
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		DefaultDirectory:     dir,
		DefaultFilename:      filename,
		Title:                "Save " + filename,
		CanCreateDirectories: true,
	})
	if err != nil || path == "" {
		return "", err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	// Record what was written, read back from disk.
	if sum, n, err := audit.HashFile(path); err == nil {
		a.LogStep(caseID, "export", map[string]any{"path": path, "sha256": sum, "bytes": n})
	}
	return path, nil
}

func isDir(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() }

// ShowInFolder opens the folder holding path (or the runs folder) in the
// file manager.
func (a *App) ShowInFolder(path string) error {
	if path != "" {
		return selectInFolder(path)
	}
	dir, err := a.RunsDir()
	if err != nil {
		return err
	}
	os.MkdirAll(dir, 0o755)
	return openPath(dir)
}

// openPath opens a file or folder with the system's default program.
func openPath(p string) error {
	if goruntime.GOOS == "windows" {
		return exec.Command("explorer", p).Start()
	}
	return exec.Command("xdg-open", p).Start()
}

// eventWriter sends crawl output to the page as "crawl:log" events. Output
// is batched and sent from one goroutine, so lines arrive in order.
type eventWriter struct {
	ctx  context.Context
	mu   sync.Mutex
	buf  strings.Builder
	stop chan struct{}
	done chan struct{}
	seq  int // events sent; the page puts them back in order
}

// LogChunk is one "crawl:log" event.
type LogChunk struct {
	Seq  int    `json:"seq"`
	Text string `json:"text"`
}

func newEventWriter(ctx context.Context) *eventWriter {
	w := &eventWriter{ctx: ctx, stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(w.done)
		t := time.NewTicker(120 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				w.flush()
			case <-w.stop:
				w.flush()
				return
			}
		}
	}()
	return w
}

func (w *eventWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.buf.Write(p)
	w.mu.Unlock()
	return len(p), nil
}

func (w *eventWriter) flush() {
	w.mu.Lock()
	s := w.buf.String()
	w.buf.Reset()
	w.mu.Unlock()
	if s != "" {
		w.seq++
		runtime.EventsEmit(w.ctx, "crawl:log", LogChunk{w.seq, s})
	}
}

// Close sends what is left and stops the sender.
func (w *eventWriter) Close() { close(w.stop); <-w.done }

// CrawlDone is the "crawl:done" event payload.
type CrawlDone struct {
	Edges   string `json:"edges"`
	Nodes   string `json:"nodes"`
	Have    bool   `json:"have"`
	Stopped bool   `json:"stopped"`
	Error   string `json:"error"`
	Logs    int    `json:"logs"`  // how many "crawl:log" events came before this one
	Audit   string `json:"audit"` // the audit log's final hash, if one was kept
}

// StartCrawl runs the eth or btc crawler in the background with the given
// command-line options. "__KEY__" in args stands for apiKey, so the key never
// passes through the page's log. Output arrives as "crawl:log" events and the
// end as one "crawl:done" event.
func (a *App) StartCrawl(chain string, args []string, apiKey string) error {
	if err := a.writable(); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		return errors.New("a crawl is already running")
	}
	// apiKey may hold several keys, one per line, for __KEY__, __KEY2__, …
	keys := strings.Split(apiKey, "\n")
	argv := make([]string, len(args))
	for i, s := range args {
		if strings.HasPrefix(s, "__KEY") && strings.HasSuffix(s, "__") {
			n := 1
			if v := strings.TrimSuffix(strings.TrimPrefix(s, "__KEY"), "__"); v != "" {
				n, _ = strconv.Atoi(v)
			}
			if n >= 1 && n <= len(keys) {
				s = keys[n-1]
			} else {
				s = ""
			}
		}
		argv[i] = s
	}
	j, err := job.Prepare("graph-viewer", chain, argv)
	if err != nil {
		return err
	}
	out, nodes := j.Out, j.NodesOut
	run := j.Run
	ctx, cancel := context.WithCancel(a.ctx)
	a.cancel = cancel
	w := newEventWriter(a.ctx)
	go func() {
		started := time.Now()
		err := run(ctx, crawl.Log{Out: w, Err: w})
		w.Close()
		d := CrawlDone{Edges: out, Nodes: nodes, Logs: w.seq, Audit: j.FinalHash}
		if st, e := os.Stat(out); e == nil && st.ModTime().After(started.Add(-time.Second)) {
			d.Have = true
		}
		switch {
		case errors.Is(err, context.Canceled):
			d.Stopped = true
		case err != nil:
			d.Error = err.Error()
			for _, k := range keys {
				d.Error = strings.ReplaceAll(d.Error, apiKeyOr(k), "***")
			}
		}
		a.mu.Lock()
		a.cancel = nil
		a.mu.Unlock()
		cancel()
		runtime.EventsEmit(a.ctx, "crawl:done", d)
	}()
	return nil
}

func apiKeyOr(k string) string {
	if k == "" {
		return "\x00"
	}
	return k
}

// StopCrawl stops the running crawl; it saves what it has found so far.
func (a *App) StopCrawl() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
	}
}

// Version is the app version.
func (a *App) Version() string { return Version }

// SameKey returns the address the same private key has on the other side:
// Tron for an EVM address, EVM for a Tron one, or "" for anything else.
func (a *App) SameKey(addr string) string {
	if t := tron.FromHex(addr); strings.HasPrefix(addr, "0x") && strings.HasPrefix(t, "T") {
		return t // FromHex returns its input when it can't convert it
	}
	return tron.ToHex(addr)
}

// selfTest (GV_SELFTEST=1) checks that the page, its libraries and the Go
// bindings load in the real window, runs the rendered regression checks in
// selftest.js, prints a JSON report and quits; it exits 1 if a check failed.
const selfTestJS = `setTimeout(function () {
  var r = { title: document.title, native: !!(window.GV && GV.native), sigma: typeof Sigma !== 'undefined',
    graphology: typeof graphology !== 'undefined', layouts: typeof graphologyLibrary !== 'undefined',
    fflate: typeof fflate !== 'undefined', font: document.fonts && document.fonts.check('16px Manrope'),
    crawlButton: !!document.getElementById('crawl2'), subtle: !!(window.crypto && crypto.subtle), locked: document.body.classList.contains('viewlocked'), stats: (document.getElementById('stats') || {}).textContent };
  var s = document.createElement('script');
  s.src = 'selftest.js';
  s.onload = function () { gvSelfTest().then(function (f) { r.failures = f; }, function (e) { r.failures = [String(e)]; })
    .then(function () { window.go.main.App.SelfTestReport(JSON.stringify(r)); }); };
  document.body.appendChild(s);
}, 1500);`

func (a *App) domReady(ctx context.Context) {
	if os.Getenv("GV_SELFTEST") == "1" {
		runtime.WindowExecJS(ctx, selfTestJS)
	}
}

// SelfTestReport prints the self-test result and closes the app.
func (a *App) SelfTestReport(report string) {
	if os.Getenv("GV_SELFTEST") != "1" {
		return
	}
	fmt.Println("SELFTEST", report)
	var r struct{ Failures []string }
	if json.Unmarshal([]byte(report), &r) != nil || len(r.Failures) > 0 {
		os.Exit(1)
	}
	runtime.Quit(a.ctx)
}

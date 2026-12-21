package casepkg

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/audit"
)

// ReviewDir holds reviewers' sign-offs inside a package. Each review is a
// folder with its own audit log, which records the package it reviewed (its
// SHA-256 and package-log hash), the reviewer, the verdict and the remarks,
// and is timestamped. The package's own files and log are left untouched.
const ReviewDir = "reviews"

// Verdicts a reviewer can give.
var Verdicts = map[string]string{
	"approved":   "Approved",
	"remarks":    "Approved with remarks",
	"objections": "Objections",
}

// Review is one reviewer's sign-off as read back from a package.
type Review struct {
	Folder    string `json:"folder"`
	Reviewer  string `json:"reviewer"`
	Role      string `json:"role,omitempty"`
	Verdict   string `json:"verdict"`
	Remarks   string `json:"remarks,omitempty"`
	Time      string `json:"time"`
	Reviewed  string `json:"reviewed_sha256"` // the package as the reviewer saw it
	Checked   bool   `json:"package_checked_ok"`
	Intact    bool   `json:"intact"`
	Timestamp string `json:"timestamp,omitempty"`
}

// SignOff is what a reviewer records.
type SignOff struct {
	Reviewer string             `json:"reviewer"`
	Role     string             `json:"role"`
	Verdict  string             `json:"verdict"`
	Remarks  string             `json:"remarks"`
	Version  string             `json:"-"`
	Stamp    audit.StampOptions `json:"-"`
}

// Signed says where the reviewed package was written.
type Signed struct {
	Path     string `json:"path"`
	SHA256   string `json:"sha256"`
	LogHash  string `json:"log_hash"`
	Folder   string `json:"folder"`
	Stamped  bool   `json:"stamped"`
	StampErr string `json:"stamp_error,omitempty"`
}

var nameSafe = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// Sign adds a review to an opened package and writes the result as a new
// .zip next to the original (or into outDir if that is not writable). The
// original package is never changed.
func Sign(ctx context.Context, o Opened, s SignOff, outDir string) (Signed, error) {
	var res Signed
	if strings.TrimSpace(s.Reviewer) == "" {
		return res, errors.New("give the reviewer's name")
	}
	if _, ok := Verdicts[s.Verdict]; !ok {
		return res, fmt.Errorf("verdict must be approved, remarks or objections")
	}
	if s.Verdict != "approved" && strings.TrimSpace(s.Remarks) == "" {
		return res, errors.New("say what the remarks or objections are")
	}
	now := time.Now().UTC()
	folder := now.Format("2006-01-02T15-04-05Z") + "_" + strings.Trim(nameSafe.ReplaceAllString(s.Reviewer, "_"), "_")
	dir := filepath.Join(o.Dir, ReviewDir, folder)
	l, err := audit.Create(dir, nil, false)
	if err != nil {
		return res, err
	}
	host, _ := os.Hostname()
	l.Add("start", map[string]any{"tool": "graph-viewer", "version": s.Version, "session": "review", "host": host})
	l.Add("package checked", map[string]any{"package": filepath.Base(o.Path), "sha256": o.SHA256, "package_log": o.Package.Head, "ok": o.OK, "problems": o.Problems})
	l.Add("review", map[string]any{"reviewer": s.Reviewer, "role": s.Role, "verdict": s.Verdict, "verdict_text": Verdicts[s.Verdict], "remarks": s.Remarks})
	h, err := l.Close(map[string]any{"status": "signed"})
	if err != nil {
		return res, err
	}
	res.LogHash, res.Folder = h, ReviewDir+"/"+folder
	if s.Stamp.OTS || s.Stamp.TSA.URL != "" {
		sctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		_, err := audit.Stamp(sctx, dir, s.Stamp)
		cancel()
		if err != nil {
			res.StampErr = err.Error()
		} else {
			res.Stamped = true
		}
	}
	base := strings.TrimSuffix(filepath.Base(o.Path), ".zip")
	if i := strings.Index(base, "_reviewed-"); i > 0 {
		base = base[:i]
	}
	name := base + "_reviewed-" + now.Format("2006-01-02T15-04-05Z") + ".zip"
	res.Path = filepath.Join(filepath.Dir(o.Path), name)
	if err := zipDir(o.Dir, o.Prefix, res.Path); err != nil {
		os.Remove(res.Path)
		res.Path = filepath.Join(outDir, name)
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return res, err
		}
		if err := zipDir(o.Dir, o.Prefix, res.Path); err != nil {
			return res, err
		}
	}
	res.SHA256, _, err = audit.HashFile(res.Path)
	return res, err
}

// readReviews verifies and reads every review in an unpacked package.
func readReviews(ctx context.Context, dir, head string, online bool, problems *[]string) []Review {
	ents, _ := os.ReadDir(filepath.Join(dir, ReviewDir))
	var out []Review
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		p := filepath.Join(dir, ReviewDir, e.Name())
		rep, err := audit.Check(ctx, p, online)
		rv := Review{Folder: ReviewDir + "/" + e.Name()}
		if err != nil {
			*problems = append(*problems, rv.Folder+": "+err.Error())
			out = append(out, rv)
			continue
		}
		rv.Intact = rep.OK() && rep.Closed
		for _, pr := range rep.Problems {
			*problems = append(*problems, fmt.Sprintf("%s, line %d: %s", rv.Folder, pr.Line, pr.What))
		}
		for _, pc := range rep.Timestamps {
			if pc.Problem == "" {
				rv.Timestamp = pc.Kind + ": " + pc.Status
			}
		}
		es, _ := audit.ReadEntries(filepath.Join(p, audit.FileName))
		for _, en := range es {
			switch en.Kind {
			case "package checked":
				rv.Reviewed, _ = en.Data["sha256"].(string)
				rv.Checked, _ = en.Data["ok"].(bool)
				if h, _ := en.Data["package_log"].(string); h != head {
					*problems = append(*problems, rv.Folder+": this review is of a different package (its package log hash does not match)")
					rv.Intact = false
				}
			case "review":
				rv.Time = en.Time
				rv.Reviewer, _ = en.Data["reviewer"].(string)
				rv.Role, _ = en.Data["role"].(string)
				rv.Verdict, _ = en.Data["verdict"].(string)
				rv.Remarks, _ = en.Data["remarks"].(string)
			}
		}
		out = append(out, rv)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time < out[j].Time })
	return out
}

package audit

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/ots"
	"github.com/CesarHPMP/graph-viewer/internal/tsa"
)

// Timestamps pin a log to a moment in time from outside this computer. The
// hash of the log's latest entry (which, through the chain, covers every
// entry before it) is sent to:
//
//   - OpenTimestamps: anchored in a Bitcoin block a few hours later; free.
//   - an RFC 3161 authority: signed at once. In Brazil an ICP-Brasil ACT gives
//     the timestamp full legal standing.
//
// Proofs are kept in <log folder>/timestamps/<entry hash>.ots and .tsr.

// TimestampDir is the folder for proofs, next to the log.
const TimestampDir = "timestamps"

// StampOptions says which timestamps to get.
type StampOptions struct {
	OTS bool
	TSA tsa.Config // URL empty: none
}

// StampResult reports what was obtained.
type StampResult struct {
	Hash      string    `json:"hash"`
	Seq       int       `json:"seq"`
	OTSFile   string    `json:"ots_file,omitempty"`
	OTSError  string    `json:"ots_error,omitempty"`
	Calendars int       `json:"calendars,omitempty"`
	TSRFile   string    `json:"tsr_file,omitempty"`
	TSRTime   time.Time `json:"tsr_time,omitempty"`
	TSA       string    `json:"tsa,omitempty"`
	TSAError  string    `json:"tsa_error,omitempty"`
}

// LastEntry returns the hash and number of a log's last entry.
func LastEntry(path string) (string, int, error) {
	r, err := Verify(path)
	if err != nil {
		return "", 0, err
	}
	if r.Entries == 0 {
		return "", 0, errors.New("the log is empty")
	}
	if !r.OK() {
		return "", 0, fmt.Errorf("the log does not verify (%s), so it is not timestamped", r.Problems[0].What)
	}
	return r.Head, r.Entries, nil
}

// Stamp timestamps the log's latest entry hash. path is the log folder or
// file. It fails only if no timestamp at all could be obtained.
func Stamp(ctx context.Context, path string, o StampOptions) (StampResult, error) {
	logPath := logFile(path)
	head, seq, err := LastEntry(logPath)
	if err != nil {
		return StampResult{}, err
	}
	res := StampResult{Hash: head, Seq: seq}
	digest, _ := hex.DecodeString(head)
	dir := filepath.Join(filepath.Dir(logPath), TimestampDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return res, err
	}
	if o.OTS {
		c := ots.NewClient()
		f, _, err := c.Stamp(ctx, digest, 2)
		if err == nil {
			p := filepath.Join(dir, head+".ots")
			if err = ots.Write(p, f); err == nil {
				res.OTSFile = p
				_, _, pend := ots.Status(f)
				res.Calendars = len(pend)
			}
		}
		if err != nil {
			res.OTSError = err.Error()
		}
	}
	if o.TSA.URL != "" {
		raw, info, err := tsa.Stamp(ctx, o.TSA, digest)
		if err == nil {
			p := filepath.Join(dir, head+".tsr")
			if err = os.WriteFile(p, raw, 0o644); err == nil {
				res.TSRFile, res.TSRTime, res.TSA = p, info.Time, info.TSA
			}
		}
		if err != nil {
			res.TSAError = err.Error()
		}
	}
	if res.OTSFile == "" && res.TSRFile == "" {
		msgs := []string{}
		if res.OTSError != "" {
			msgs = append(msgs, "OpenTimestamps: "+res.OTSError)
		}
		if res.TSAError != "" {
			msgs = append(msgs, "RFC 3161: "+res.TSAError)
		}
		if len(msgs) == 0 {
			msgs = append(msgs, "no timestamp service chosen")
		}
		return res, errors.New(strings.Join(msgs, "; "))
	}
	return res, nil
}

func logFile(path string) string {
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		return filepath.Join(path, FileName)
	}
	return path
}

// Check is Verify plus the timestamp proofs kept next to the log. Online,
// pending OpenTimestamps proofs are upgraded and saved, and Bitcoin anchors
// are checked against block headers; offline, proofs are only read.
func Check(ctx context.Context, path string, online bool) (Report, error) {
	r, err := Verify(path)
	if err != nil {
		return r, err
	}
	r.Timestamps = checkProofs(ctx, filepath.Dir(r.Path), r.hashes, online)
	for _, pc := range r.Timestamps {
		if pc.Problem != "" {
			r.Problems = append(r.Problems, Problem{pc.Seq, fmt.Sprintf("timestamp %s: %s", pc.File, pc.Problem)})
		}
	}
	return r, nil
}

// ProofCheck is the state of one timestamp proof.
type ProofCheck struct {
	File      string   `json:"file"`
	Kind      string   `json:"kind"` // "OpenTimestamps" or "RFC 3161"
	Hash      string   `json:"hash"`
	Seq       int      `json:"seq"` // the entry it covers; 0 if none
	Status    string   `json:"status"`
	Complete  bool     `json:"complete"`
	Time      string   `json:"time,omitempty"`
	Authority string   `json:"authority,omitempty"`
	Details   []string `json:"details,omitempty"`
	Problem   string   `json:"problem,omitempty"`
}

// checkProofs looks at every proof next to the log. hashes maps each entry
// hash to its number. Online, pending OpenTimestamps proofs are upgraded
// (and saved) and Bitcoin attestations are checked against block headers.
func checkProofs(ctx context.Context, base string, hashes map[string]int, online bool) []ProofCheck {
	dir := filepath.Join(base, TimestampDir)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	names := []string{}
	for _, e := range ents {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	var out []ProofCheck
	for _, n := range names {
		p := filepath.Join(dir, n)
		ext := filepath.Ext(n)
		hash := strings.TrimSuffix(n, ext)
		pc := ProofCheck{File: filepath.Join(TimestampDir, n), Hash: hash, Seq: hashes[hash]}
		switch ext {
		case ".ots":
			pc.Kind = "OpenTimestamps"
			checkOTS(ctx, p, &pc, online)
		case ".tsr":
			pc.Kind = "RFC 3161"
			checkTSR(p, &pc)
		default:
			continue
		}
		if pc.Seq == 0 && pc.Problem == "" {
			pc.Problem = "covers a hash that is not an entry of this log"
		}
		out = append(out, pc)
	}
	return out
}

func checkOTS(ctx context.Context, p string, pc *ProofCheck, online bool) {
	f, err := ots.Read(p)
	if err != nil {
		pc.Problem = err.Error()
		return
	}
	if hex.EncodeToString(f.Digest) != pc.Hash {
		pc.Problem = "the proof is for a different hash than its file name says"
		return
	}
	if online {
		c := ots.NewClient()
		if changed, err := c.Upgrade(ctx, f); err != nil {
			pc.Details = append(pc.Details, "upgrade: "+err.Error())
		} else if changed {
			if err := ots.Write(p, f); err == nil {
				pc.Details = append(pc.Details, "upgraded with the calendars' completed proof")
			}
		}
		for _, r := range c.Verify(ctx, f) {
			if r.OK {
				pc.Complete = true
				pc.Status = fmt.Sprintf("anchored in Bitcoin block %d", r.Height)
				pc.Time = r.Time.Format(time.RFC3339)
				pc.Details = append(pc.Details, fmt.Sprintf("Bitcoin block %d (%s) has this proof's merkle root: the hash existed before %s", r.Height, r.BlockHash, r.Time.Format(time.RFC3339)))
			} else if r.Height > 0 && strings.HasPrefix(r.Error, "could not read") {
				pc.Details = append(pc.Details, r.Error)
			} else if r.Height > 0 {
				pc.Problem = fmt.Sprintf("Bitcoin block %d: %s", r.Height, r.Error)
			}
		}
	}
	complete, heights, pending := ots.Status(f)
	if !pc.Complete {
		switch {
		case complete && !online:
			pc.Status = fmt.Sprintf("complete (Bitcoin block %d); check it online with --online", heights[0])
		case complete:
			pc.Status = fmt.Sprintf("claims Bitcoin block %d but could not be checked", heights[0])
		default:
			pc.Status = fmt.Sprintf("pending at %d calendar(s); Bitcoin confirmation usually takes a few hours", len(pending))
		}
	}
}

func checkTSR(p string, pc *ProofCheck) {
	raw, err := os.ReadFile(p)
	if err != nil {
		pc.Problem = err.Error()
		return
	}
	digest, _ := hex.DecodeString(pc.Hash)
	info, err := tsa.Check(raw, digest)
	if err != nil {
		pc.Problem = err.Error()
		return
	}
	pc.Complete = true
	pc.Time = info.Time.Format(time.RFC3339Nano)
	pc.Authority = info.TSA
	pc.Status = "signed by the authority at " + info.Time.Format(time.RFC3339)
	if info.ICPBrasil {
		pc.Details = append(pc.Details, "claims ICP-Brasil (chain not checked)")
	} else {
		pc.Details = append(pc.Details, "no ICP-Brasil certificate")
	}
	pc.Details = append(pc.Details, "signature checked with the certificate in the timestamp; confirm the authority's chain with: openssl ts -verify -in "+filepath.Base(p)+" -digest "+pc.Hash+" -CAfile <chain>.pem")
}

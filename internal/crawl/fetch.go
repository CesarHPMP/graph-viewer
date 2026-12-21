package crawl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// ErrFetchFailed means the server never gave a real answer (rate limiting,
// server or network errors through every retry). It must never be read as
// "no data".
var ErrFetchFailed = errors.New("fetch failed")

// ReusedHeader marks an answer served from saved answers (see apicache).
// It needs no rate-limit pause, since the server wasn't asked.
const ReusedHeader = "X-Gv-Reused-Fetched-At"

// RetryScale shortens the waits between retries; tests set it to 0.
var RetryScale = 1.0

// Pace spaces a client's calls: Sleep seconds after each answer, doubled (up
// to Max) after a rate limit and halved back toward Floor after 25 calls
// without one. A nil Pace never waits between answers.
type Pace struct {
	Sleep, Floor, Max float64
	calm              int
}

// Fetch sends the request newReq builds and returns the body and status of
// the first real answer. Rate limits (HTTP 429, or a body limited says is
// one), server errors and network errors are retried: waits start at 10s
// and double up to 2 minutes, with a 5-minute pause after three rate limits
// in a row, up to 8 tries. After that the error wraps ErrFetchFailed.
// Other statuses (404, 400…) are returned for the caller to judge.
func Fetch(ctx context.Context, hc *http.Client, newReq func() (*http.Request, error), limited func([]byte) bool, pace *Pace, log Log) ([]byte, int, error) {
	const tries, maxBackoff, sustained, cooldown = 8, 120.0, 3, 300.0
	backoff, inARow := 10.0, 0
	var last error
	for attempt := 1; attempt <= tries; attempt++ {
		req, err := newReq()
		if err != nil {
			return nil, 0, err
		}
		body, status, reused, err := do(hc, req)
		switch {
		case ctx.Err() != nil:
			return nil, 0, ctx.Err()
		case err == nil && status != 429 && status < 500 && !(limited != nil && status == 200 && limited(body)):
			if pace != nil && !reused {
				if pace.calm++; pace.calm >= 25 && pace.Sleep > pace.Floor {
					pace.Sleep, pace.calm = max(pace.Floor, pace.Sleep/2), 0
					log.Errorf("  [i] no rate limits lately: now waiting %ss between calls", strconv.FormatFloat(pace.Sleep, 'f', -1, 64))
				}
				if err := Sleep(ctx, pace.Sleep); err != nil {
					return nil, 0, err
				}
			}
			return body, status, nil
		case err != nil || status >= 500:
			if err == nil {
				err = fmt.Errorf("HTTP %d", status)
			}
			last = err
			log.Errorf("  [!] request failed (%s): %v", req.URL.Host, err)
			if err := Sleep(ctx, RetryScale*float64(attempt)*2); err != nil {
				return nil, 0, err
			}
			continue
		}
		// A rate limit: slow down for the rest of the run, then wait it out.
		last, inARow = errors.New("rate limited"), inARow+1
		if pace != nil {
			pace.calm = 0
			if pace.Sleep < pace.Max {
				pace.Sleep = min(max(pace.Sleep*2, 1), pace.Max)
				log.Errorf("  [!] slowing down: now waiting %ss between calls", strconv.FormatFloat(pace.Sleep, 'f', -1, 64))
			}
		}
		wait := backoff
		if inARow >= sustained {
			log.Errorf("  [!] sustained rate-limiting detected (%d consecutive 429s). Pausing %ds to let the session recover ...", inARow, int(cooldown))
			wait, backoff, inARow = cooldown, 10, 0
		} else {
			log.Errorf("  [!] rate limited, sleeping %ds (attempt %d/%d) ...", int(backoff), attempt, tries)
			backoff = min(backoff*2, maxBackoff)
		}
		if err := Sleep(ctx, RetryScale*wait); err != nil {
			return nil, 0, err
		}
	}
	return nil, 0, fmt.Errorf("%w: no answer after %d tries (%v). Do NOT treat this as 'no data'", ErrFetchFailed, tries, last)
}

// EtherscanRateLimited spots Etherscan's rate limit, which comes with HTTP 200.
func EtherscanRateLimited(body []byte) bool {
	var d struct{ Status, Result any }
	return json.Unmarshal(body, &d) == nil && fmt.Sprint(d.Status) == "0" && strings.Contains(strings.ToLower(fmt.Sprint(d.Result)), "rate limit")
}

func do(hc *http.Client, req *http.Request) ([]byte, int, bool, error) {
	resp, err := hc.Do(req)
	if ue := (*url.Error)(nil); errors.As(err, &ue) {
		err = ue.Err // without the URL, which can hold an API key
	}
	if err != nil {
		return nil, 0, false, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	return body, resp.StatusCode, resp.Header.Get(ReusedHeader) != "", err
}

// Scale writes an integer amount of base units (wei, satoshi, token units)
// as an exact decimal with dec decimals, the way Python prints a float with
// a whole value ("7.0", "1.5"). ok is false when raw isn't an integer.
func Scale(raw string, dec int) (string, bool) {
	n, ok := new(big.Int).SetString(strings.TrimSpace(raw), 10)
	if !ok {
		return "", false
	}
	s := new(big.Rat).SetFrac(n, new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(dec)), nil)).FloatString(dec)
	if dec > 0 {
		s = strings.TrimRight(s, "0")
	}
	if strings.HasSuffix(s, ".") || dec == 0 {
		s = strings.TrimSuffix(s, ".") + ".0"
	}
	return s, true
}

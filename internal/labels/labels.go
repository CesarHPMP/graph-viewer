// Package labels names addresses that belong to known services (exchanges,
// mixers, scams…) using CryptoLabel's free API (cryptolabel.io), which covers
// Bitcoin, Ethereum and Tron. Without a key it allows 1,000 lookups a day; a
// free account's key (GV_CRYPTOLABEL_KEY) raises that.
//
// Looking an address up tells the service which addresses are being looked
// at, so it is off unless asked for (--lookup-labels), and every call goes
// through the crawl's audit log like any other API call.
package labels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/CesarHPMP/graph-viewer/internal/crawl"
)

// APIBase is CryptoLabel's endpoint. Tests point it at a mock.
var APIBase = "https://cryptolabel.io/api/v1"

// Entity is what is known about an address.
type Entity struct {
	Name     string // "Binance"
	Category string // "exchange"
	Label    string // every label: "Exchange Cold Wallet (Centralized Exchange), High Volume (Flow)"
	Source   string // "cryptolabel.io"
}

// Lookup names up to limit addresses of chain ("bitcoin", "ethereum",
// "tron"). Addresses with no known owner are left out of the result. It
// stops early, keeping what it has, when the service refuses (for example
// past the daily limit): answered says how many addresses it got through,
// and err why the next one failed.
func Lookup(ctx context.Context, chain string, addrs []string, limit int, transport http.RoundTripper, log crawl.Log) (out map[string]Entity, answered int, err error) {
	out = map[string]Entity{}
	if limit <= 0 {
		limit = 200
	}
	if len(addrs) > limit {
		log.Errorf("  [labels] looking up the first %d of %d addresses (--lookup-limit)", limit, len(addrs))
		addrs = addrs[:limit]
	}
	hc := &http.Client{Timeout: 20 * time.Second, Transport: transport}
	key := os.Getenv("GV_CRYPTOLABEL_KEY")
	found := 0
	for _, a := range addrs {
		var e Entity
		if e, err = one(ctx, hc, key, chain, a); err != nil {
			if ctx.Err() == nil {
				log.Errorf("  [labels] stopped after %d lookup(s): %v", answered, err)
			}
			break
		}
		answered++
		if e.Name != "" || e.Label != "" {
			out[a] = e
			found++
		}
		if err = crawl.Sleep(ctx, 0.2); err != nil {
			break
		}
	}
	log.Printf("[labels] %d of %d address(es) have a known owner (cryptolabel.io)", found, len(addrs))
	return out, answered, err
}

type answer struct {
	Entity struct {
		Name             string `json:"name"`
		ReadableCategory string `json:"readableCategory"`
		Category         string `json:"category"`
	} `json:"entity"`
	Labels []struct {
		ReadableType     string `json:"readableType"`
		ReadableCategory string `json:"readableCategory"`
	} `json:"labels"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func one(ctx context.Context, hc *http.Client, key, chain, addr string) (Entity, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", APIBase+"/address/"+chain+"/"+url.PathEscape(addr), nil)
	if err != nil {
		return Entity{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "graph-viewer (github.com/CesarHPMP/graph-viewer)")
	if key != "" {
		req.Header.Set("X-API-Key", key)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return Entity{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Entity{}, err
	}
	var a answer
	_ = json.Unmarshal(body, &a)
	switch {
	case resp.StatusCode == 404 || resp.StatusCode == 400:
		return Entity{}, nil // unknown or not an address of that chain
	case resp.StatusCode != 200:
		msg := a.Message
		if msg == "" {
			msg = strings.TrimSpace(string(body[:min(len(body), 160)]))
		}
		return Entity{}, fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
	}
	if a.Entity.Name == "" && len(a.Labels) == 0 { // an address it doesn't know is named "Unknown"
		return Entity{}, errors.New("no owner field in the answer")
	}
	if strings.EqualFold(a.Entity.Name, "unknown") && len(a.Labels) == 0 {
		return Entity{}, nil // the service doesn't know this address
	}
	e := Entity{Name: a.Entity.Name, Category: a.Entity.ReadableCategory, Source: "cryptolabel.io"}
	if strings.EqualFold(e.Name, "unknown") {
		e.Name = ""
	}
	if e.Category == "" {
		e.Category = a.Entity.Category
	}
	var all []string
	for _, l := range a.Labels {
		s := l.ReadableType
		if l.ReadableCategory != "" {
			s += " (" + l.ReadableCategory + ")"
		}
		all = append(all, s)
	}
	e.Label = strings.Join(all, ", ")
	return e, nil
}

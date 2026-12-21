package tags

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// OpenSanctions republishes official crypto wallet lists under CC BY-NC 4.0,
// which allows non-commercial use only. They are never bundled with the app:
// the user downloads them, and they become packs in the library, so every
// check that reads the library sees them. A listing is a lead to confirm with
// the publisher, not a sanction by itself.
const OpenSanctionsLicence = "OpenSanctions data, CC BY-NC 4.0: non-commercial use only (https://www.opensanctions.org/licensing/)"

// OpenSanctionsLists are the crypto wallet datasets, by OpenSanctions id,
// with who publishes each list.
var OpenSanctionsLists = []struct{ ID, Publisher string }{
	{"il_mod_crypto", "NBCTF, Ministério da Defesa de Israel"},
	{"us_fbi_lazarus_crypto", "FBI (EUA), carteiras do Grupo Lazarus"},
}

// UpdateOpenSanctions downloads the lists into dir/opensanctions as TagPacks
// and returns each pack written.
func UpdateOpenSanctions(ctx context.Context, dir string, rt http.RoundTripper, now time.Time) ([]Pack, error) {
	get := downloader(ctx, rt)
	if err := os.MkdirAll(filepath.Join(dir, "opensanctions"), 0o755); err != nil {
		return nil, err
	}
	var out []Pack
	for _, l := range OpenSanctionsLists {
		url := "https://data.opensanctions.org/datasets/latest/" + l.ID + "/entities.ftm.json"
		data, err := get(url)
		if err != nil {
			return out, err
		}
		ts, noAddr, err := wallets(data, l.Publisher)
		if err != nil {
			return out, err
		}
		h := Header{Title: "OpenSanctions: " + l.Publisher, Creator: "OpenSanctions", Source: url, Category: "sanction",
			Description: fmt.Sprintf("%s. Each tag is a lead: confirm it with the publisher. %d listed wallet(s) known only by an exchange account number are left out.", OpenSanctionsLicence, noAddr)}
		pack, err := Marshal(h, ts, now)
		if err != nil {
			return out, err
		}
		path := filepath.Join(dir, "opensanctions", l.ID+".yaml")
		if err := os.WriteFile(path, pack, 0o644); err != nil {
			return out, err
		}
		p, _, err := ParsePack(pack, path)
		if err != nil {
			return out, err
		}
		out = append(out, p)
	}
	return out, nil
}

// wallets reads the CryptoWallet entities of a FollowTheMoney export, naming
// each wallet's holder.
func wallets(data []byte, publisher string) ([]NewTag, int, error) {
	type entity struct {
		ID, Caption, Schema string
		FirstSeen           string              `json:"first_seen"`
		Props               map[string][]string `json:"properties"`
	}
	var es []entity
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		var e entity
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return nil, 0, err
		}
		es = append(es, e)
	}
	if err := sc.Err(); err != nil {
		return nil, 0, err
	}
	names, orders := map[string]string{}, map[string][]string{}
	for _, e := range es {
		names[e.ID] = e.Caption
		if e.Schema == "Sanction" && len(e.Props["entity"]) > 0 {
			o := strings.Join(e.Props["startDate"], ", ") + " (" + strings.Join(e.Props["authorityId"], ", ") + ")"
			if end := e.Props["endDate"]; len(end) > 0 {
				o += ", encerrado em " + strings.Join(end, ", ")
			}
			orders[e.Props["entity"][0]] = append(orders[e.Props["entity"][0]], o)
		}
	}
	// Wallets known only by an exchange account number have no address to match.
	var ts []NewTag
	noAddr := 0
	for _, e := range es {
		if e.Schema != "CryptoWallet" {
			continue
		}
		if len(e.Props["publicKey"]) == 0 {
			noAddr++
		}
		var holders []string
		for _, h := range e.Props["holder"] {
			holders = append(holders, names[h])
		}
		when := "em " + strings.Join(orders[e.ID], "; ")
		if len(orders[e.ID]) == 0 {
			when = "(visto na lista pelo OpenSanctions em " + strings.SplitN(e.FirstSeen, "T", 2)[0] + ")"
		}
		for _, addr := range e.Props["publicKey"] {
			ts = append(ts, NewTag{Address: addr, Label: "Listado por " + publisher + " " + when + ": " + strings.Join(holders, "; "),
				Context: strings.Join(append(e.Props["currency"], e.Props["sourceUrl"]...), " ")})
		}
	}
	return ts, noAddr, nil
}

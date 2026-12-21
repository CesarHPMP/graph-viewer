// Package tsa gets and checks RFC 3161 timestamps from a Time Stamping
// Authority. In Brazil the timestamps with full legal standing come from an
// ACT accredited by ICP-Brasil (for example SERPRO's), which speaks this
// protocol; any other RFC 3161 service works the same way for testing.
//
// The response is kept whole as a .tsr file, so it can be checked without
// this program:
//
//	openssl ts -reply -in X.tsr -text
//	openssl ts -verify -in X.tsr -digest <sha256 hex> -CAfile <TSA chain>.pem
package tsa

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/digitorus/timestamp"
)

// FreeTSA is a free public TSA, handy for trying things out. It is not
// accredited by ICP-Brasil.
const FreeTSA = "https://freetsa.org/tsr"

// Config says which authority to use.
type Config struct {
	URL      string
	Username string // HTTP Basic credentials, if the authority needs them
	Password string
	Timeout  time.Duration
}

// Info is what a timestamp says, after its signature was checked.
type Info struct {
	Time        time.Time `json:"time"`
	Accuracy    string    `json:"accuracy,omitempty"`
	Serial      string    `json:"serial"`
	Policy      string    `json:"policy"`
	TSA         string    `json:"tsa"`        // signer certificate subject
	TSAIssuer   string    `json:"tsa_issuer"` // its issuer
	ICPBrasil   bool      `json:"icp_brasil"` // a certificate names ICP-Brasil; the chain is not checked
	nonce       *big.Int
	Qualified   bool   `json:"qualified"`
	Digest      string `json:"digest"`
	SignatureOK bool   `json:"signature_ok"`
}

// Stamp asks the authority to timestamp a SHA-256 digest and returns the
// raw response (to keep as a .tsr file) and what it says.
func Stamp(ctx context.Context, c Config, digest []byte) ([]byte, *Info, error) {
	if len(digest) != 32 {
		return nil, nil, errors.New("digest must be 32 bytes (SHA-256)")
	}
	if c.URL == "" {
		return nil, nil, errors.New("no timestamp authority URL set")
	}
	nonce, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 64))
	req := &timestamp.Request{HashAlgorithm: crypto.SHA256, HashedMessage: digest, Certificates: true, Nonce: nonce}
	body, err := req.Marshal()
	if err != nil {
		return nil, nil, err
	}
	hr, err := http.NewRequestWithContext(ctx, "POST", c.URL, bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	hr.Header.Set("Content-Type", "application/timestamp-query")
	hr.Header.Set("Accept", "application/timestamp-reply")
	if c.Username != "" {
		hr.SetBasicAuth(c.Username, c.Password)
	}
	to := c.Timeout
	if to == 0 {
		to = 30 * time.Second
	}
	resp, err := (&http.Client{Timeout: to}).Do(hr)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode != 200 {
		return nil, nil, fmt.Errorf("the authority answered HTTP %d", resp.StatusCode)
	}
	info, err := Check(raw, digest)
	if err != nil {
		return nil, nil, err
	}
	if info.nonce == nil || info.nonce.Cmp(nonce) != 0 {
		return nil, nil, errors.New("the reply's nonce differs from the request's, so it may be a replayed reply")
	}
	return raw, info, nil
}

// Check parses a response (.tsr), checks its signature with the certificate
// inside it and that it covers digest. Trust in the authority's certificate
// chain (for example up to the ICP-Brasil root) is for the examiner to
// confirm with the authority's published chain.
func Check(raw, digest []byte) (*Info, error) {
	ts, err := timestamp.ParseResponse(raw)
	if err != nil {
		// A bare token (not a full response) is accepted too.
		if t2, err2 := timestamp.Parse(raw); err2 == nil {
			ts, err = t2, nil
		} else {
			return nil, fmt.Errorf("not a valid timestamp: %v", err)
		}
	}
	if ts.HashAlgorithm != crypto.SHA256 {
		return nil, errors.New("the timestamp is not over a SHA-256 digest")
	}
	if digest != nil && !bytes.Equal(ts.HashedMessage, digest) {
		return nil, errors.New("the timestamp covers a different digest")
	}
	i := &Info{Time: ts.Time.UTC(), Policy: ts.Policy.String(), Qualified: ts.Qualified, Digest: fmt.Sprintf("%x", ts.HashedMessage), nonce: ts.Nonce}
	if ts.SerialNumber != nil {
		i.Serial = ts.SerialNumber.String()
	}
	if ts.Accuracy > 0 {
		i.Accuracy = ts.Accuracy.String()
	}
	if len(ts.Certificates) == 0 {
		return i, errors.New("the timestamp has no certificate, so its signature can't be checked here")
	}
	i.SignatureOK = true // timestamp.Parse checked it against the included certificate
	signer := signerCert(ts.Certificates)
	i.TSA, i.TSAIssuer = name(signer.Subject), name(signer.Issuer)
	for _, c := range ts.Certificates {
		if strings.Contains(strings.ToUpper(c.Issuer.String()+c.Subject.String()), "ICP-BRASIL") {
			i.ICPBrasil = true
		}
	}
	return i, nil
}

// signerCert picks the certificate with the timestamping usage, or the first.
func signerCert(cs []*x509.Certificate) *x509.Certificate {
	for _, c := range cs {
		for _, u := range c.ExtKeyUsage {
			if u == x509.ExtKeyUsageTimeStamping {
				return c
			}
		}
	}
	return cs[0]
}

// name gives a short readable name: "CN (O)".
func name(n pkix.Name) string {
	s := n.CommonName
	if len(n.Organization) > 0 && n.Organization[0] != s {
		if s != "" {
			s += " (" + n.Organization[0] + ")"
		} else {
			s = n.Organization[0]
		}
	}
	if s == "" {
		s = n.String()
	}
	return s
}

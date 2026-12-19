package btc

import (
	"encoding/hex"
	"math/big"
	"strings"

	"golang.org/x/crypto/sha3"
)

// secp256k1's field prime. Decompressing a key needs only it: the curve is
// y² = x³ + 7, and as p ≡ 3 (mod 4) a square root is a power, so no
// elliptic-curve library is needed.
var secpP, _ = new(big.Int).SetString("fffffffffffffffffffffffffffffffffffffffffffffffffffffffefffffc2f", 16)

// spentKeys records, for each P2PKH or P2WPKH input of t, the EVM address of
// the public key that signed it: the same private key controls both.
func spentKeys(t Tx, out map[string]string) {
	vin, _ := t["vin"].([]any)
	for _, v := range vin {
		m, _ := v.(map[string]any)
		p, _ := m["prevout"].(map[string]any)
		var key string
		switch p["scriptpubkey_type"] {
		case "p2pkh": // scriptSig: <signature> <public key>
			asm, _ := m["scriptsig_asm"].(string)
			if f := strings.Fields(asm); len(f) == 4 {
				key = f[3]
			}
		case "v0_p2wpkh", "p2sh": // witness: [signature, compressed public key]; for p2sh, P2SH-P2WPKH
			if w, _ := m["witness"].([]any); len(w) == 2 {
				if key, _ = w[1].(string); len(key) != 66 {
					key = ""
				}
			}
		}
		if a, _ := p["scriptpubkey_address"].(string); evmAddress(key) != "" {
			out[a] = evmAddress(key)
		}
	}
}

// evmAddress is the EVM address of a secp256k1 public key given in hex,
// compressed or not, or "" if it is not a point on the curve.
func evmAddress(pub string) string {
	b, err := hex.DecodeString(pub)
	if err != nil || len(b) == 0 {
		return ""
	}
	x := new(big.Int).SetBytes(b[1:min(len(b), 33)])
	rhs := new(big.Int).Exp(x, big.NewInt(3), secpP) // x³ + 7
	rhs.Add(rhs, big.NewInt(7)).Mod(rhs, secpP)
	var y *big.Int
	switch {
	case len(b) == 65 && b[0] == 4:
		y = new(big.Int).SetBytes(b[33:])
	case len(b) == 33 && (b[0] == 2 || b[0] == 3):
		exp := new(big.Int).Rsh(new(big.Int).Add(secpP, big.NewInt(1)), 2) // (p+1)/4
		if y = new(big.Int).Exp(rhs, exp, secpP); y.Bit(0) != uint(b[0]&1) {
			y.Sub(secpP, y)
		}
	default:
		return ""
	}
	if new(big.Int).Exp(y, big.NewInt(2), secpP).Cmp(rhs) != 0 {
		return ""
	}
	h := sha3.NewLegacyKeccak256()
	h.Write(x.FillBytes(make([]byte, 32)))
	h.Write(y.FillBytes(make([]byte, 32)))
	return "0x" + hex.EncodeToString(h.Sum(nil)[12:])
}

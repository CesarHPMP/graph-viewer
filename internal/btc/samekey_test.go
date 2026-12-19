package btc

import (
	"strings"
	"testing"
)

func TestEvmAddress(t *testing.T) {
	// The key of private key 1 (the generator), compressed and not.
	const want = "0x7e5f4552091a69125d5dfcb7b8c2659029395bdf"
	for _, pub := range []string{
		"0279be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798",
		"0479be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798483ada7726a3c4655da4fbfc0e1108a8fd17b448a68554199c47d08ffb10d4b8",
	} {
		if got := evmAddress(pub); got != want {
			t.Errorf("%s: got %q", pub[:4], got)
		}
	}
	for _, bad := range []string{"", "zz", "04" + strings.Repeat("00", 64), "05" + "00"} {
		if got := evmAddress(bad); got != "" {
			t.Errorf("%q gave %q", bad, got)
		}
	}
	keys := map[string]string{}
	spentKeys(Tx{"vin": []any{
		map[string]any{"prevout": map[string]any{"scriptpubkey_type": "v0_p2wpkh", "scriptpubkey_address": "bc1w"}, "witness": []any{"30", "0279be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798"}},
		map[string]any{"prevout": map[string]any{"scriptpubkey_type": "p2pkh", "scriptpubkey_address": "1p"}, "scriptsig_asm": "OP_PUSHBYTES_72 30 OP_PUSHBYTES_33 0279be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798"},
		map[string]any{"prevout": map[string]any{"scriptpubkey_type": "p2sh", "scriptpubkey_address": "3s"}, "witness": []any{"30", "0279be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798"}},
	}}, keys)
	if len(keys) != 3 || keys["bc1w"] != want || keys["1p"] != want || keys["3s"] != want {
		t.Errorf("spentKeys: %v", keys)
	}
}

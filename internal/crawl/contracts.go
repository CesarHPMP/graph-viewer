package crawl

import (
	"regexp"
	"strings"
)

var kinds = []struct {
	kind string
	re   *regexp.Regexp
}{
	{"MIXER", regexp.MustCompile(`(?i)tornado|mixer|privacypool|privacy pool|railgun|blender|sinbad|wasabi`)},
	{"BRIDGE", regexp.MustCompile(`(?i)bridge|portal|gateway|messenger|spokepool|stargate|wormhole|layerzero|multichain|anyswap|celer|synapse|connext|hyperlane|axelar|orbiter|inbox|ccip|wrappedtokenbridge|teleport|bttc`)},
	{"SWAP", regexp.MustCompile(`(?i)router|swap|aggregat|exchange|settlement|dex|1inch|augustus|paraswap|universal|pair|pool|vault|sunswap|justswap|thorchain|maya`)},
	{"TOKEN", regexp.MustCompile(`(?i)token|erc20|trc20|tether|usd|weth|wbtc|wrapped`)},
}

// ContractKind classifies a verified contract by its name: MIXER, BRIDGE
// (funds leave for another chain), SWAP (exchanged for another asset), TOKEN,
// or CONTRACT. The name is what the explorer shows for the verified source,
// so the kind is a strong hint, not proof.
func ContractKind(name string) string {
	n := strings.TrimSpace(name)
	if n == "" {
		return ""
	}
	for _, k := range kinds {
		if k.re.MatchString(n) {
			return k.kind
		}
	}
	return "CONTRACT"
}

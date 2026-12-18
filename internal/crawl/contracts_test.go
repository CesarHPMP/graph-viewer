package crawl

import "testing"

func TestContractKind(t *testing.T) {
	for name, want := range map[string]string{
		"UniversalRouter": "SWAP", "AggregationRouterV6": "SWAP", "L1StandardBridge": "BRIDGE", "OptimismPortal": "BRIDGE",
		"SpokePool": "BRIDGE", "TornadoCashETH": "MIXER", "ETHTornado": "MIXER", "TetherToken": "TOKEN", "FiatTokenV2_2": "TOKEN",
		"GnosisSafe": "CONTRACT", "": "", "SunswapV2Router02": "SWAP", "Inbox": "BRIDGE", "WBTC": "TOKEN",
	} {
		if got := ContractKind(name); got != want {
			t.Errorf("%s: got %q want %q", name, got, want)
		}
	}
}

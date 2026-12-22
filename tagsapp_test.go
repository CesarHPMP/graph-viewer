package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/CesarHPMP/graph-viewer/internal/osint"
)

// A bech32 address typed in capitals is still found on the sanctions list.
func TestLocalMatchCapitals(t *testing.T) {
	tempHome(t)
	libraryChanged()
	t.Cleanup(libraryChanged)
	os.MkdirAll(filepath.Dir(osint.OFACCache()), 0o755)
	os.WriteFile(osint.OFACCache(), []byte(`<sdnList><sdnEntry><uid>1</uid><lastName>BAD</lastName><idList><id><idType>Digital Currency Address - XBT</idType><idNumber>bc1qbad</idNumber></id></idList></sdnEntry></sdnList>`), 0o644)
	found, err := (&App{}).LocalMatch([]string{"BC1QBAD", "bc1qbad", "BC1QGOOD"})
	if err != nil || len(found.Sanctions) != 2 {
		t.Errorf("want both forms of the listed address, got %v %v", found.Sanctions, err)
	}
}

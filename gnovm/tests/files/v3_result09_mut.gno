// PKGPATH: gno.land/r/demo/v3res09
// GNO: 0.10
package v3res09

import (
	"bytes"
	"encoding/csv"
	"strings"

	"gno.land/p/nt/grc20/v0"
	"gno.land/p/nt/seqid/v0"
)

var (
	tok    *grc20.Token
	ledger mut *grc20.PrivateLedger
	gBuf   mut *bytes.Buffer
	gCW    = csv.NewWriter(nil)
)

func init(cur realm) {
	tok, ledger = grc20.NewToken("Tok", "TT", 6, seqid.ID(1), cur)
}

// A 0.9 call given only plain values returns what it made: usable as mut.
func main(cur realm) {
	parts := strings.Split("a,b", ",")
	parts[0] = "z"
	var out strings.Builder
	cw := csv.NewWriter(&out)
	cw.Comma = ';'
	cw.Write(parts)
	cw.Flush()
	gBuf = bytes.NewBufferString("hi")
	gBuf.WriteString("!")
	addr := address("g1jg8mtutu9khhfwc4nxmuhcpftf0pajdhfvsqf5")
	if err := ledger.Mint(addr, 10); err != nil {
		panic(err)
	}
	gCW.Comma = '|'
	println(out.String(), gBuf.String(), tok.BalanceOf(addr), string(gCW.Comma))
}

// Output:
// z;b
//  hi! 10 |

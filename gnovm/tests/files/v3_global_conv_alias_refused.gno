// PKGPATH: gno.land/r/demo/v3globconvro
// GNO: 0.10
package v3globconvro

type Bytes []byte

// A slice-to-slice conversion shares its operand's array: not fresh.
var (
	gA = Bytes{1}
	gD = []byte(gA)
)

func main(cur realm) {
	gD[0] = 2
}

// Error:
// gno.land/r/demo/v3globconvro/v3_global_conv_alias_refused.gno:14:2-7: interrealm v3: cannot mutate read-only reference gD<VPBlock(3,2)>[(const (0 int))] (requires mut qualifier)

// PKGPATH: gno.land/r/demo/v3convaliasro
// GNO: 0.10
package v3convaliasro

type Bytes []byte

// The conversion aliases a read-only operand, so its result stays read-only.
func upper(b Bytes) {
	bs := []byte(b)
	bs[0] = 'Z'
}

func main(cur realm) {
	upper(Bytes("abc"))
}

// Error:
// gno.land/r/demo/v3convaliasro/v3_conv_alias_ro_refused.gno:10:2-7: gno 0.10: cannot mutate read-only reference bs[0] (requires mut qualifier)

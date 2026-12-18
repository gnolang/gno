// PKGPATH: gno.land/r/demo/v3roconvw
// GNO: 0.10
package v3roconvw

import "unicode/utf8"

var gBuf = []byte("abcd")

// unicode/utf8 is still gno 0.9 (sort moved to 0.10 and now refuses ro statically).
func encHelper(ro []byte) { utf8.EncodeRune(ro, 'x') }

// Converting is allowed in a read-only helper; writing through the result is not.
func main(cur realm) {
	encHelper(gBuf)
	println(string(gBuf))
}

// Error:
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): p<VPBlock(2,0)>[(const (0 int))]

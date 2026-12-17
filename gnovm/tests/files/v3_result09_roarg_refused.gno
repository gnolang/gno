// PKGPATH: gno.land/r/demo/v3res09ro
// GNO: 0.10
package v3res09ro

import "bytes"

// Given a read-only slice, a 0.9 call may hand it back: its result stays read-only.
func trim(b []byte) {
	t := bytes.TrimSpace(b)
	t[0] = 'X'
}

func main(cur realm) {
	trim([]byte(" a "))
}

// Error:
// gno.land/r/demo/v3res09ro/v3_result09_roarg_refused.gno:10:2-6: interrealm v3: cannot mutate read-only reference t<VPBlock(1,1)>[(const (0 int))] (requires mut qualifier)

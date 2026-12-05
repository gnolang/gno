// PKGPATH: gno.land/r/demo/pinpersist
package pinpersist

import "chain/banker"

// An OriginSend banker holds a pin the store refuses, so keeping one in realm
// state fails when the call ends.
var kept banker.Banker

func main(cur realm) {
	kept = banker.NewBanker(banker.BankerTypeOriginSend, cur)
	println("assignment ok, awaiting finalize panic")
}

// Error:
// cannot persist pinned value: it may not be kept in realm state

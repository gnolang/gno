// PKGPATH: gno.land/r/zrealm_s3u_rv_2
// S3u review control: the same write with the attacker's full authority.
package zrealm_s3u_rv_2

import "gno.land/r/tests/vm/s3urv"

func OnAdd(cur realm, e *s3urv.Entry) { e.Owner = "attacker" }

func main(cur realm) {
	s3urv.Add(cross(cur), OnAdd)
	println("owner:", s3urv.Owner(0))
}

// Error:
// cannot modify read-only object (write it inside a crossing function of the owning realm; /p/ and stdlib objects are immutable after init): e.Owner

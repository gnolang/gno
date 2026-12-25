// PKGPATH: gno.land/r/demo/prevoverride
package prevoverride

import "testing"

// A callee keeping cur.Previous() holds a copy that is never current,
// also when testing.SetRealm has made the caller's cur a user realm.

func Keep(cur realm) func() bool {
	kept := cur.Previous()
	return func() bool { return kept.IsCurrent() }
}

func main(cur realm) {
	testing.SetRealm(testing.NewUserRealm("g1user"))
	println("user override:", Keep(cross(cur))())
}

// Output:
// user override: false

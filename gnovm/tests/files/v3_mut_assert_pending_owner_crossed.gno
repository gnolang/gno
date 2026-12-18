// PKGPATH: gno.land/r/demo/v3pendingcrossed
// GNO: 0.10
package v3pendingcrossed

// Passing another realm's unsaved slot through a crossing call does not
// make the caller its owner.

import (
	"filetests/extern/v3lnd9"

	"gno.land/p/nt/avl/v0"
	"gno.land/r/tests/vm/v3pending"
)

func keep(cur realm, x any) {}

func main(cur realm) {
	v3pending.Run(cross(cur), func(cur realm) {
		p := v3pending.Pending()
		keep(cross(cur), p)
		t := avl.NewTree()
		v3lnd9.Put(t, "k", p)
		v, _ := t.GetMut("k")
		*v.(mut *int) = 99
	})
}

// Error:
// interrealm v3: cannot assert mut *int: object is owned by another realm

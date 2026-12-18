// PKGPATH: gno.land/r/demo/v3pendingcaller
// GNO: 0.10
package v3pendingcaller

// A realm suspended in a crossing call keeps its unsaved slot: a caller
// reaching it through a non-crossing getter cannot assert it mutable.

import (
	"filetests/extern/v3lnd9"

	"gno.land/p/nt/avl/v0"
	"gno.land/r/tests/vm/v3pending"
)

func main(cur realm) {
	v3pending.Run(cross(cur), func(cur realm) {
		own := new(int)
		t := avl.NewTree()
		t.SetMut("own", own)
		v3lnd9.Put(t, "k", v3pending.Pending())
		v, _ := t.GetMut("own")
		*v.(mut *int) = 7 // the caller's own fresh object stays mutable
		println("own:", *own)
		v, _ = t.GetMut("k")
		p := v.(mut *int)
		*p = 99
	})
}

// Output:
// own: 7

// Error:
// interrealm v3: cannot assert mut *int: object is owned by another realm

// PKGPATH: gno.land/p/demo/v3avlsetmutro
// GNO: 0.10
package v3avlsetmutro

import "gno.land/p/nt/avl/v0"

type S struct{ f int }

func leak(s *S) {
	t := avl.NewTree()
	t.SetMut("k", s)
	v, _ := t.GetMut("k")
	v.(mut *S).f = 9
}

func main() {
	s := &S{f: 1}
	leak(s)
	println(s.f)
}

// Error:
// gno.land/p/demo/v3avlsetmutro/v3_avl_setmut_ro_refused.gno:11:2-18: interrealm v3: cannot pass or assign read-only value of type *gno.land/p/demo/v3avlsetmutro.S where interface {} (mut) is required

// PKGPATH: gno.land/r/forgeptrmap
package forgeptrmap

import "gno.land/r/tests/vm/forgezero"

// A missed read of a map made here yields a zero value of another realm's
// struct type: it is made here, so it is refused like any other.
func main(cur realm) {
	p := &map[int]forgezero.Cap{}
	q := new(map[int]forgezero.Cap)
	_ = q
	println((*p)[0].Execute(cross(cur)), forgezero.Count())
}

// Error:
// cannot allocate gno.land/r/tests/vm/forgezero.Cap in realm gno.land/r/forgeptrmap

// TypeCheckError:
// gno.land/r/forgeptrmap/zrealm_forge_ptrmap.gno:9:2: cannot hold a value of gno.land/r/tests/vm/forgezero.Cap outside its realm (use a pointer); gno.land/r/forgeptrmap/zrealm_forge_ptrmap.gno:9:7: cannot hold a value of gno.land/r/tests/vm/forgezero.Cap outside its realm (use a pointer); gno.land/r/forgeptrmap/zrealm_forge_ptrmap.gno:9:8: cannot hold a value of gno.land/r/tests/vm/forgezero.Cap outside its realm (use a pointer); gno.land/r/forgeptrmap/zrealm_forge_ptrmap.gno:10:2: cannot hold a value of gno.land/r/tests/vm/forgezero.Cap outside its realm (use a pointer); gno.land/r/forgeptrmap/zrealm_forge_ptrmap.gno:10:7: cannot hold a value of gno.land/r/tests/vm/forgezero.Cap outside its realm (use a pointer); gno.land/r/forgeptrmap/zrealm_forge_ptrmap.gno:11:6: cannot hold a value of gno.land/r/tests/vm/forgezero.Cap outside its realm (use a pointer); gno.land/r/forgeptrmap/zrealm_forge_ptrmap.gno:12:12: cannot hold a value of gno.land/r/tests/vm/forgezero.Cap outside its realm (use a pointer)

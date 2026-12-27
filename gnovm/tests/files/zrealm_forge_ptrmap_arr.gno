// PKGPATH: gno.land/r/forgeptrmaparr
package forgeptrmaparr

import "gno.land/r/tests/vm/forgezero"

func main(cur realm) {
	p := &map[int][2]forgezero.Cap{}
	println((*p)[0][1].Execute(cross(cur)), forgezero.Count())
}

// Error:
// cannot allocate gno.land/r/tests/vm/forgezero.Cap in realm gno.land/r/forgeptrmaparr

// TypeCheckError:
// gno.land/r/forgeptrmaparr/zrealm_forge_ptrmap_arr.gno:7:2: cannot hold a value of gno.land/r/tests/vm/forgezero.Cap outside its realm (use a pointer); gno.land/r/forgeptrmaparr/zrealm_forge_ptrmap_arr.gno:7:7: cannot hold a value of gno.land/r/tests/vm/forgezero.Cap outside its realm (use a pointer); gno.land/r/forgeptrmaparr/zrealm_forge_ptrmap_arr.gno:7:8: cannot hold a value of gno.land/r/tests/vm/forgezero.Cap outside its realm (use a pointer); gno.land/r/forgeptrmaparr/zrealm_forge_ptrmap_arr.gno:8:12: cannot hold a value of gno.land/r/tests/vm/forgezero.Cap outside its realm (use a pointer)

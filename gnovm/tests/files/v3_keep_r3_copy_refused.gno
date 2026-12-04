// PKGPATH: gno.land/r/demo/keepr3caller
// GNO: 0.10
package keepr3caller

import "gno.land/r/tests/vm/s3uprobe"

func main(cur realm) {
	cp := *s3uprobe.Last()
	println(cp.Owner)
}

// Error:
// gno.land/r/demo/keepr3caller/v3_keep_r3_copy_refused.gno:8:8-24: interrealm v3 (R3): cannot construct, embed, or copy foreign realm "gno.land/r/tests/vm/s3uprobe" value type gno.land/r/tests/vm/s3uprobe.Entry outside its defining realm (use pointer *T instead)

// TypeCheckError:
// gno.land/r/demo/keepr3caller/v3_keep_r3_copy_refused.gno:8:2: cannot hold a value of gno.land/r/tests/vm/s3uprobe.Entry outside its realm (use a pointer); gno.land/r/demo/keepr3caller/v3_keep_r3_copy_refused.gno:8:8: cannot hold a value of gno.land/r/tests/vm/s3uprobe.Entry outside its realm (use a pointer)

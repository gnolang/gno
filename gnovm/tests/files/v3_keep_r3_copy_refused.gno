// PKGPATH: gno.land/r/demo/keepr3caller
// GNO: 0.10
package keepr3caller

import "gno.land/r/tests/vm/s3uprobe"

func main(cur realm) {
	s3uprobe.Add(cross(cur), func() {})
	cp := *s3uprobe.Last()
	println(cp.Owner)
}

// Error:
// cannot copy gno.land/r/tests/vm/s3uprobe.Entry outside realm gno.land/r/tests/vm/s3uprobe (use a pointer)

// TypeCheckError:
// gno.land/r/demo/keepr3caller/v3_keep_r3_copy_refused.gno:9:2: cannot hold a value of gno.land/r/tests/vm/s3uprobe.Entry outside its realm (use a pointer); gno.land/r/demo/keepr3caller/v3_keep_r3_copy_refused.gno:9:8: cannot hold a value of gno.land/r/tests/vm/s3uprobe.Entry outside its realm (use a pointer)

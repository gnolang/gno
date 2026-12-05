// PKGPATH: gno.land/r/demo/copyhidden
// GNO: 0.10
package copyhidden

import "gno.land/r/tests/vm/fvx"

// An unexported field ties an unnamed struct to the realm declaring it.
func main(cur realm) {
	v := fvx.Hidden()
	println(v)
}

// Error:
// cannot copy struct{n int} outside realm gno.land/r/tests/vm/fvx (use a pointer)

// TypeCheckError:
// gno.land/r/demo/copyhidden/v3_copy_hidden_field.gno:9:2: cannot hold a value of struct{n int} outside its realm (use a pointer); gno.land/r/demo/copyhidden/v3_copy_hidden_field.gno:9:7: cannot hold a value of struct{n int} outside its realm (use a pointer); gno.land/r/demo/copyhidden/v3_copy_hidden_field.gno:10:10: cannot hold a value of struct{n int} outside its realm (use a pointer)

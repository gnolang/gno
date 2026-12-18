// PKGPATH: gno.land/p/demo/v3mutderef
// GNO: 0.10
package v3mutderef

// `mut` before a dereference is not a type and is refused, as `mut p` is.
func main() {
	x := 1
	p := &x
	z := mut *(p)
	println(z)
}

// Error:
// gno.land/p/demo/v3mutderef/v3_mut_deref_refused.gno:9:11-15: mut *p<VPBlock(1,1)> is not a type

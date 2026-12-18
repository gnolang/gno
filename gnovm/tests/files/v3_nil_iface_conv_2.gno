// PKGPATH: gno.land/p/demo/v3nic2
// GNO: 0.10
package v3nic2

// A scoped callback cannot be stored in a variable declared by x := any(nil).
func lend(cb scoped func()) any {
	x := any(nil)
	x = cb
	return x
}

func main() {
	n := 0
	s := lend(func() { n++ })
	s.(func())()
	println(n)
}

// Error:
// gno.land/p/demo/v3nic2/v3_nil_iface_conv_2.gno:8:2-3: interrealm v3 (R2/R4): scoped value of type func() cannot escape its lexical call frame (assignment to interface {})

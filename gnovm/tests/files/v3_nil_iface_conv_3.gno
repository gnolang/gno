// PKGPATH: gno.land/p/demo/v3nic3
// GNO: 0.10
package v3nic3

// The variable of a type switch on any(nil) has type any.
func lend(cb scoped func()) any {
	switch x := any(nil).(type) {
	default:
		x = cb
		return x
	}
}

func main() {
	n := 0
	s := lend(func() { n += 10 })
	s.(func())()
	println(n)
}

// Error:
// gno.land/p/demo/v3nic3/v3_nil_iface_conv_3.gno:9:3-4: interrealm v3 (R2/R4): scoped value of type func() cannot escape its lexical call frame (assignment to interface {})

// PKGPATH: gno.land/p/demo/v3af2
// GNO: 0.10
package v3af2

type T struct{ F int }

func leak(ro *T) {
	var f func() *T = func() *T { return ro }
	var a any = f
	g, ok := a.(func() mut *T)
	println(ok, g == nil)
	switch h := a.(type) {
	case func() mut *T:
		h().F = 9
	default:
		println("no match")
	}
}

func main() { t := &T{F: 1}; leak(t); println(t.F) }

// Output:
// false true
// no match
// 1

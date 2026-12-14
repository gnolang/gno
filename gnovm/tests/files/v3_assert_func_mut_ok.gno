// PKGPATH: gno.land/p/demo/v3af3
// GNO: 0.10
package v3af3

type T struct{ F int }

func mk() mut *T { return &T{F: 1} }

func main() {
	var a any = mk
	p := a.(func() mut *T)()
	p.F = 9
	switch h := a.(type) {
	case func() mut *T:
		q := h()
		q.F++
		println(q.F)
	}
	g, ok := a.(func() mut *T)
	println(ok, g != nil, p.F)
	// A func literal keeps its marks too.
	var b any = func() mut *T { return mk() }
	r := b.(func() mut *T)()
	r.F++
	println(r.F)
	// The marks are part of the func type: no looser view.
	_, ok = a.(func() *T)
	println(ok)
}

// Output:
// 2
// true true 9
// 2
// false

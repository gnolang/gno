// PKGPATH: gno.land/r/demo/v3directscopedcallback
// GNO: 0.10
package v3directscopedcallback

type Box struct{ V int }

var box = &Box{V: 1}

type doer interface {
	do(f scoped func())
}

type T struct{}

func (T) do(f scoped func()) { f() }

func main(cur realm) {
	var t T
	t.do(func() { box.V++ })
	println("V:", box.V)
}

// Output:
// V: 2

// PKGPATH: gno.land/r/demo/zz3k3d
// GNO: 0.10
package zz3k3d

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

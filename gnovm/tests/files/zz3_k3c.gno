// PKGPATH: gno.land/r/demo/zz3k3c
// GNO: 0.10
package zz3k3c

type Box struct{ V int }

var box = &Box{V: 1}

type doer interface {
	do(f scoped func())
}

type T struct{}

func (T) do(f scoped func()) { f() }

func main(cur realm) {
	var d doer = T{}
	d.do(func() { box.V++ })
	println("V:", box.V)
}

// Output:
// V: 2

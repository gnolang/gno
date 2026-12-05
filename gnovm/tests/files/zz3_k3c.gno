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

// Error:
// gno.land/r/demo/zz3k3c/zz3_k3c.gno:18:6-18: interrealm v3: non-mut interface method do cannot take mut or scoped parameter f of type func() (use mut interface)

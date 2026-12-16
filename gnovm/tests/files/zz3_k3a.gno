// PKGPATH: gno.land/r/demo/zz3k3a
// GNO: 0.10
package zz3k3a

type Box struct{ V int }

var box = &Box{V: 1}

type doer interface {
	do(b mut *Box)
}

type T struct{}

func (T) do(b mut *Box) { b.V++ }

func main(cur realm) {
	var d doer = T{}
	d.do(box)
	println("V:", box.V)
}

// Error:
// gno.land/r/demo/zz3k3a/zz3_k3a.gno:18:6-18: interrealm v3: non-mut interface method do cannot take mut or scoped parameter b of type mut *gno.land/r/demo/zz3k3a.Box (use mut interface)

// PKGPATH: gno.land/r/demo/v3ifacemutparamcall
// GNO: 0.10
package v3ifacemutparamcall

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

// Output:
// V: 2

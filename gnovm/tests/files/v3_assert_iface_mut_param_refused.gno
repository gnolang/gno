// PKGPATH: gno.land/r/demo/v3assertifacemutparamrefused
// GNO: 0.10
package v3assertifacemutparamrefused

type Box struct{ V int }

type T struct{}

func (t *T) put(b mut *Box) { b.V++ }

type W interface{ put(b *Box) }

var saved = &Box{V: 1}

var t = &T{}

func main(cur realm) {
	var x any = t
	w := x.(W)
	w.put(saved)
	println("box:", saved.V)
}

// Error:
// *gno.land/r/demo/v3assertifacemutparamrefused.T doesn't implement non-mut interface {put func(*gno.land/r/demo/v3assertifacemutparamrefused.Box)} (method put has incompatible mut/scoped parameter qualifier)

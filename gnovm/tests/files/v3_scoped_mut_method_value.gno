// PKGPATH: gno.land/r/demo/v3scopedmutmethodvalue
// GNO: 0.10
package v3scopedmutmethodvalue

type Acc struct{ N int }

func (a mut *Acc) add(d int) { a.N += d }

var acc = &Acc{}

func withScoped(f scoped func(int), d int) { f(d) }

func main(cur realm) {
	withScoped(acc.add, 5)
	println("N:", acc.N)
}

// Output:
// N: 5

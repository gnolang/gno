// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

type T struct{ n int }

func incr(t mut *T) mut func() { return func() { t.n++ } }

var g = &T{}

func main(cur realm) {
	t := &T{}
	f := incr(t)
	f()
	f()
	println(t.n)
	h := incr(g)
	h()
	println(g.n)
}

// Output:
// 2
// 1

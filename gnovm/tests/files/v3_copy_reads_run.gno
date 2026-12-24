// PKGPATH: gno.land/r/demo/copyreads
// GNO: 0.10
package copyreads

import "gno.land/r/tests/vm/fvx"

// Reads that copy nothing run: a field or call after an index, a
// dereference or an assertion, a range key, len, a bare type switch,
// a closure, a method value through an interface holding a pointer.
func main(cur realm) {
	println(fvx.Arr[0].Val(), fvx.Arr[1].N)
	println((*fvx.Ptr()).N, (*fvx.Ptr()).Val())
	println(fvx.Boxes[0].(fvx.T).N, fvx.Boxes[0].(fvx.T).Val())
	println(fvx.M["x"].N)
	for i := range fvx.Arr {
		println(i)
	}
	p := &fvx.Arr
	for i := range *p {
		println(i)
	}
	q := &fvx.Arr[1]
	println(q.N, len(fvx.Arr))
	switch fvx.Boxes[0].(type) {
	case fvx.T:
		println("T")
	}
	f := func() int { return fvx.Ptr().Val() }
	var i fvx.I = fvx.Ptr()
	g := i.Val
	println(f(), g())
}

// Output:
// 100 200
// 1 1
// 7 7
// 0
// 0
// 1
// 0
// 1
// 200 2
// T
// 1 1

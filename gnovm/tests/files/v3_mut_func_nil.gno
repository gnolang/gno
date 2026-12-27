// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func none() mut func() int { return nil }

func main(cur realm) {
	var f mut func() int = nil
	f = nil
	println(f == nil, none() == nil)
	c := 0
	f = func() int { c++; return c }
	println(f != nil, f())
}

// Output:
// true true
// true 1

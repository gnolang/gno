// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

type T struct{ next mut func() int }

func counter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
func use(f mut func() int) int { return f() + f() }
func main(cur realm) {
	t := &T{next: counter()}
	println(t.next(), use(t.next))
	m := []mut func() int{counter()}
	println(m[0](), m[0]())
	type Gen mut func() int
	var g Gen = counter()
	println(g())
}

// Output:
// 1 5
// 1 2
// 1

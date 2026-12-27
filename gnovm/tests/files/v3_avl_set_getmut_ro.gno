// PKGPATH: gno.land/p/demo/v3avlsetgetmut
// GNO: 0.10
package v3avlsetgetmut

import "gno.land/p/nt/avl/v0"

type S struct{ f int }

// A value stored with Set never comes back writable; one stored with
// SetMut does, and Get shows both.
func main() {
	s := &S{f: 1}
	var ro *S = s
	t := avl.NewTree()
	t.Set("ro", ro)
	t.SetMut("rw", s)
	v, ok := t.GetMut("ro")
	println(v == nil, ok)
	v, ok = t.GetMut("rw")
	v.(mut *S).f = 9
	println(ok, t.Get("ro").(*S).f, t.Get("rw").(*S).f)
	t.Set("rw", ro)
	_, ok = t.GetMut("rw")
	println(ok, t.Size())
}

// Output:
// true false
// true 9 9
// false 2

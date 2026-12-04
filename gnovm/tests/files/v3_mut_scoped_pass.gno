// PKGPATH: gno.land/r/demo/v3mutscopedpass
// GNO: 0.10
package v3mutscopedpass

import (
	"gno.land/p/nt/avl/v0"
	"gno.land/r/tests/vm/s3uprobe"
)

type Box struct {
	V int
}

func (b mut *Box) add(d int) {
	b.V += d
}

type adder interface {
	add(int)
}

func bumpPtr(p mut *Box, d int) { p.V += d }

func mutSlice(s mut []int) mut []int {
	s[0] = 10
	return append(s, 20)
}

func mutMap(m mut map[string]int) {
	m["a"] = 5
	delete(m, "drop")
}

func viaMutIface(a mut adder, d int) {
	a.add(d)
}

func withScoped(cb scoped func(int), x int) {
	cb(x)
}

var saved = &Box{V: 1}

func main(cur realm) {
	bumpPtr(saved, 4)                           // 5
	withScoped(func(d int) { saved.add(d) }, 5) // 10
	var ai mut adder = saved
	viaMutIface(ai, 2) // 12

	s := []int{1}
	s = mutSlice(s)

	m := map[string]int{"drop": 9}
	mutMap(m)

	tr := avl.NewTree()
	tr.Set("k", saved)
	raw, _ := tr.GetMut("k")
	got := raw.(mut *Box)
	got.add(8) // 20

	caught := revive(func() {
		s3uprobe.Add(cross(cur), func() { panic("boom") })
	})

	println("box:", saved.V, "slice:", s[0], s[1], "map:", m["a"], len(m), "revive:", caught != nil)
}

// Output:
// box: 20 slice: 10 20 map: 5 1 revive: true

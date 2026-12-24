// PKGPATH: gno.land/p/demo/msr
// GNO: 0.10
package msr

type L []mut L

type M map[string]mut M

type N interface{ mut Next() mut N }

type node struct{ n int }

func (x mut *node) Next() mut N { return x }

func grow(l mut L) { l[0] = append(l[0], nil) }

func main() {
	l := L{L{}, nil}
	grow(l)
	m := M{"a": M{}}
	m["a"]["b"] = nil
	var n mut N = &node{n: 2}
	println(len(l), len(l[0]), len(m["a"]), n.Next() != nil)
}

// Output:
// 2 1 1 true

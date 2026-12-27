// PKGPATH: gno.land/p/demo/v3vi7
// GNO: 0.10
package v3vi7

type T struct{ F int }
type S struct{ p mut *T }

func (s S) poke() { s.p.F = 9 }

type N struct {
	*N
	p mut *T
}
type I interface{ poke() }

func f(n *N) any { return n }

func main() { println(f(&N{}) != nil) }

// Output:
// true

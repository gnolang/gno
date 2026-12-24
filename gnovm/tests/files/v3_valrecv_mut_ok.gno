// PKGPATH: gno.land/p/demo/v3vr6
// GNO: 0.10
package v3vr6

type T struct{ F int }
type S struct{ p mut *T }

func (s S) poke() { s.p.F = 9 }

func ok(s mut *S) { s.poke() }

func main() {
	s := &S{p: &T{F: 1}}
	ok(s)
	x := *s
	x.poke()
	println(s.p.F)
}

// Output:
// 9

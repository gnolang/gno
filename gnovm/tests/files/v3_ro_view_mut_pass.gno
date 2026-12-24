// PKGPATH: gno.land/p/demo/rovpass
// GNO: 0.10
package rovpass

type T struct {
	f int
	a [2]int
}

func (t mut *T) set(v int) { t.f = v }

type In struct{ p mut *T }

type S struct {
	in In
	t  T
}

// The same shapes through a writable holder stay allowed.
func write(s mut *S, ps mut []mut *S, m mut map[string]S) {
	s.in.p.f = 1
	x := *s
	x.in.p.f++
	q := &s.in.p.f
	*q++
	sl := s.t.a[:]
	sl[0] = 4
	ps[0].t.set(5)
	ps[0].in.p.set(6)
	m["a"].in.p.f++
}

func main() {
	s := &S{in: In{p: &T{}}}
	o := &S{in: In{p: &T{}}}
	write(s, []mut *S{o}, map[string]S{"a": *s})
	println(s.in.p.f, s.t.a[0], o.t.f, o.in.p.f)
}

// Output:
// 4 4 5 6

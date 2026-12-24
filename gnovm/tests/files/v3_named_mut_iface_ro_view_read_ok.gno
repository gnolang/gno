// PKGPATH: gno.land/p/demo/roic
// GNO: 0.10

// A read-only view of a mut interface may call its methods (ADR §3.1).
package roic

type Bumper interface {
	mut Bump()
	Get() int
}

type Ctr struct{ N int }

func (c mut *Ctr) Bump() { c.N++ }
func (c *Ctr) Get() int  { return c.N }

type Holder struct{ S mut Bumper }

func poke(h *Holder) { println(h.S.Get()) }

func main() {
	c := &Ctr{}
	poke(&Holder{S: c})
	println(c.N)
}

// Output:
// 0
// 0

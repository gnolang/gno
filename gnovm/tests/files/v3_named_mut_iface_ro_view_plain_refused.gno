// PKGPATH: gno.land/p/demo/roie
// GNO: 0.10

// The view may call Bump, as the plain Bumper it narrows to; Ctr.Bump takes
// a mut receiver, so it runs read-only and cannot write c.
package roie

type Bumper interface {
	Bump()
	Get() int
}

type Ctr struct{ N int }

func (c mut *Ctr) Bump() { c.N++ }
func (c *Ctr) Get() int  { return c.N }

type Holder struct{ S mut Bumper }

func poke(h *Holder) { var b Bumper = h.S; b.Bump() }

func main() {
	c := &Ctr{}
	poke(&Holder{S: c})
	println(c.N)
}

// Error:
// cannot modify object owned by another realm from library code (call a crossing function of the owning realm): c<VPBlock(1,0)>.N

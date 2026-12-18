// PKGPATH: gno.land/p/demo/roib
// GNO: 0.10

// The view may call Bump, as the plain Bumper it narrows to; Ctr.Bump takes
// a mut receiver, so it runs read-only and cannot write c.
package roib

type Bumper interface {
	Bump()
	Get() int
}

type Ctr struct{ N int }

func (c mut *Ctr) Bump() { c.N++ }
func (c *Ctr) Get() int  { return c.N }

type Holder struct{ S mut Bumper }

func poke(h *Holder) { x := h.S; x.Bump() }

func main() {
	c := &Ctr{}
	poke(&Holder{S: c})
	println(c.N)
}

// Error:
// method Bump was called through plain interface gno.land/p/demo/roib.Bumper, so it runs read-only (take it as mut gno.land/p/demo/roib.Bumper): c<VPBlock(1,0)>.N

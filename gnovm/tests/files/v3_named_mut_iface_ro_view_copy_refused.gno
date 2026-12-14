// PKGPATH: gno.land/p/demo/roib
// GNO: 0.10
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
// gno.land/p/demo/roib/v3_named_mut_iface_ro_view_copy_refused.gno:17:34-42: interrealm v3: cannot mutate read-only reference x<VPBlock(1,1)>.Bump (requires mut qualifier)

// PKGPATH: gno.land/p/demo/roia
// GNO: 0.10
package roia

type Bumper interface {
	Bump()
	Get() int
}

type Ctr struct{ N int }

func (c mut *Ctr) Bump() { c.N++ }
func (c *Ctr) Get() int  { return c.N }

type Holder struct{ S mut Bumper }

func poke(h *Holder) { h.S.Bump() }

func main() {
	c := &Ctr{}
	poke(&Holder{S: c})
	println(c.N)
}

// Error:
// gno.land/p/demo/roia/v3_named_mut_iface_ro_view_call_refused.gno:17:24-34: interrealm v3: cannot mutate read-only reference h<VPBlock(1,0)>.S.Bump (requires mut qualifier)

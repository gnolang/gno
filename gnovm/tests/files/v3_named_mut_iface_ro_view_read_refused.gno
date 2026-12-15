// PKGPATH: gno.land/p/demo/roic
// GNO: 0.10
package roic

type Bumper interface {
	Bump()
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

// Error:
// gno.land/p/demo/roic/v3_named_mut_iface_ro_view_read_refused.gno:17:32-41: interrealm v3: cannot mutate read-only reference h<VPBlock(1,0)>.S.Get (requires mut qualifier)

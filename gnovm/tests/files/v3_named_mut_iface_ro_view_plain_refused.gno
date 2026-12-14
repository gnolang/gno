// PKGPATH: gno.land/p/demo/roie
// GNO: 0.10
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
// gno.land/p/demo/roie/v3_named_mut_iface_ro_view_plain_refused.gno:17:28-42: interrealm v3: cannot convert mutable interface gno.land/p/demo/roie.Bumper to non-mut interface gno.land/p/demo/roie.Bumper

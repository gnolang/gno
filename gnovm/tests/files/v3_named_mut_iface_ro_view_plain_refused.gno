// PKGPATH: gno.land/p/demo/roie
// GNO: 0.10

// The view may call Bump, as the plain Bumper it narrows to; Ctr.Bump takes
// a mut receiver, so it runs read-only and cannot write c.
package roie

type Bumper interface {
	mut Bump()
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
// gno.land/p/demo/roie/v3_named_mut_iface_ro_view_plain_refused.gno:20:44-52: gno 0.10: cannot call mut method Bump on read-only gno.land/p/demo/roie.Bumper (requires mut gno.land/p/demo/roie.Bumper)

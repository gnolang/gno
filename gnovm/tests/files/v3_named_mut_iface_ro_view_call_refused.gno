// PKGPATH: gno.land/p/demo/roia
// GNO: 0.10

// The view may call Bump, as the plain Bumper it narrows to; Ctr.Bump takes
// a mut receiver, so it runs read-only and cannot write c.
package roia

type Bumper interface {
	mut Bump()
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
// gno.land/p/demo/roia/v3_named_mut_iface_ro_view_call_refused.gno:20:24-34: gno 0.10: cannot call mut method Bump on read-only gno.land/p/demo/roia.Bumper (requires mut gno.land/p/demo/roia.Bumper)

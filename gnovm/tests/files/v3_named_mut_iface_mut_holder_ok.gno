// PKGPATH: gno.land/p/demo/roid
// GNO: 0.10
package roid

type Bumper interface {
	mut Bump()
	Get() int
}

type Ctr struct{ N int }

func (c mut *Ctr) Bump() { c.N++ }
func (c *Ctr) Get() int  { return c.N }

type Holder struct{ S mut Bumper }

func poke(h mut *Holder) { h.S.Bump() }

func main() {
	c := &Ctr{}
	poke(&Holder{S: c})
	println(c.N)
}

// Output:
// 1

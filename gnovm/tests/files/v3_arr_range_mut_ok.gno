// PKGPATH: gno.land/p/demo/arrrange
// GNO: 0.10
package arrrange

type Box struct{ F int }
type MPtrs mut []mut *Box
type Bumper interface {
	Bump()
}
type Ctr struct{ N int }

func (c mut *Ctr) Bump() { c.N++ }

type Holder struct{ S mut Bumper }
type Outer struct{ H *Holder }
type OuterV struct{ H Holder }

func main() {
	b := &Box{}
	arr := [1]mut *Box{b}
	for _, v := range arr {
		v.F = 9
	}
	println(b.F)
}

// Output:
// 9

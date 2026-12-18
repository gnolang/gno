// PKGPATH: gno.land/p/demo/v3iem2
// GNO: 0.10
package v3iem2

type Item struct{ F int }

type Mutator interface{ Set(v int) }
type MM mut Mutator

func (i mut *Item) Set(v int) { i.F = v }

// A method promoted from an embedded mut interface runs read-only through a plain one.
type Wrap struct{ MM }

func give(it mut *Item) Mutator {
	var w MM = it
	return Wrap{MM: w}
}

func main() {
	t := &Item{F: 1}
	give(t).Set(77)
	println(t.F)
}

// Error:
// method Set was called through plain interface gno.land/p/demo/v3iem2.Mutator, so it runs read-only (take it as mut gno.land/p/demo/v3iem2.Mutator): i<VPBlock(1,0)>.F

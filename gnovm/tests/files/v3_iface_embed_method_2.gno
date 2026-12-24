// PKGPATH: gno.land/p/demo/v3iem2
// GNO: 0.10
package v3iem2

type Item struct{ F int }

type Mutator interface{ mut Set(v int) }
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
// gno.land/p/demo/v3iem2/v3_iface_embed_method_2.gno:22:2-17: gno 0.10: cannot call mut method Set on read-only gno.land/p/demo/v3iem2.Mutator (requires mut gno.land/p/demo/v3iem2.Mutator)

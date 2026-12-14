// PKGPATH: gno.land/p/demo/v3iem2
// GNO: 0.10
package v3iem2

type Item struct{ F int }

type Mutator interface{ Set(v int) }
type MM mut Mutator

func (i mut *Item) Set(v int) { i.F = v }

// A method promoted from an embedded mut interface needs a mut interface.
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
// gno.land/p/demo/v3iem2/v3_iface_embed_method_2.gno:17:2-20: interrealm v3: cannot satisfy non-mut interface gno.land/p/demo/v3iem2.Mutator with gno.land/p/demo/v3iem2.Wrap because method Set requires a mut receiver or takes a mut/scoped parameter (use mut gno.land/p/demo/v3iem2.Mutator)

// PKGPATH: gno.land/p/demo/v3iem1
// GNO: 0.10
package v3iem1

type Item struct{ F int }

type Getter interface{ Get() *Item }
type MutGetter interface{ Get() mut *Item }

type roG struct{ p *Item }

func (g roG) Get() *Item { return g.p }

// A method promoted from an embedded interface keeps its signature's marks.
type Wrap struct{ Getter }

func set(ro *Item) {
	var mg mut MutGetter = Wrap{Getter: roG{p: ro}}
	mg.Get().F = 99
}

func main() {
	t := &Item{F: 1}
	set(t)
	println(t.F)
}

// Error:
// gno.land/p/demo/v3iem1/v3_iface_embed_method_1.gno:18:6-49: interrealm v3: cannot satisfy interface gno.land/p/demo/v3iem1.MutGetter with gno.land/p/demo/v3iem1.Wrap because method Get has incompatible mut/scoped result qualifier

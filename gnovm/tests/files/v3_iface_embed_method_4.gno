// PKGPATH: gno.land/p/demo/v3iem4
// GNO: 0.10
package v3iem4

type Item struct{ F int }

type Getter interface{ Get() *Item }

type Mutator interface{ mut Set(v int) }
type MM mut Mutator

type roG struct{ p *Item }

func (g roG) Get() *Item { return g.p }

func (i mut *Item) Set(v int) { i.F = v }

type GWrap struct{ Getter }
type MWrap struct{ MM }

// Promoted methods of embedded interfaces satisfy matching interfaces.
func main() {
	t := &Item{F: 1}
	var g Getter = GWrap{Getter: roG{p: t}}
	var a any = GWrap{Getter: roG{p: t}}
	_, ok := a.(Getter)
	var w MM = t
	var m mut Mutator = &MWrap{MM: w}
	m.Set(5)
	println(g.Get().F, ok)
}

// Output:
// 5 true

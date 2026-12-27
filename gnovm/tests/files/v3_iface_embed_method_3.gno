// PKGPATH: gno.land/p/demo/v3iem3
// GNO: 0.10
package v3iem3

type Item struct{ F int }

type Getter interface{ Get() *Item }
type MutGetter interface{ Get() mut *Item }

type roG struct{ p *Item }

func (g roG) Get() *Item { return g.p }

type Wrap struct{ Getter }

// A run-time assertion resolves methods promoted from an embedded interface.
func main() {
	t := &Item{F: 1}
	var a mut any = &Wrap{Getter: roG{p: t}}
	_, ok := a.(mut MutGetter)
	println(ok)
}

// Output:
// false

// PKGPATH: gno.land/p/demo/v3fm3
// GNO: 0.10
package v3fm3

type T struct{ F int }

type S struct{}

func (S) Get() mut *T { return &T{F: 2} }

type Getter interface{ Get() *T }

func main() {
	// A method may return more than the interface asks.
	var g Getter = S{}
	println(g.Get().F)
}

// Output:
// 2

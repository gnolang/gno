// PKGPATH: gno.land/r/demo/v3mutifaceparam
// GNO: 0.10
package v3mutifaceparam

type Box struct{ V int }

type T struct{}

func (t *T) put(b mut *Box) { b.V++ }

type W interface{ put(b *Box) }

type Bag struct{ v any }

func (b mut *Bag) put(x any)                        { b.v = x }
func (b mut *Bag) getMut() mut any { return b.v }

var saved = &Box{V: 1}

func main(cur realm) {
	bag := &Bag{}
	bag.put(&T{})
	if _, ok := bag.getMut().(mut W); ok {
		panic("should not match")
	}
	w := bag.getMut().(mut W)
	w.put(saved)
}

// Error:
// *gno.land/r/demo/v3mutifaceparam.T doesn't implement mut interface {put func(*gno.land/r/demo/v3mutifaceparam.Box)} (method put has incompatible mut/scoped parameter qualifier)

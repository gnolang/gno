// PKGPATH: gno.land/p/demo/e2
// GNO: 0.10
package e2

type T struct{ F int }
type H struct{ t *T }

func (h H) Get() *T { return h.t }

type MG interface{ Get() mut *T }

func leak(ro *T) {
	var a mut any = &H{ro}
	a.(mut MG).Get().F = 9
}
func main() { t := &T{F: 1}; leak(t); println(t.F) }

// Error:
// *gno.land/p/demo/e2.H doesn't implement mut interface {Get func() mut *gno.land/p/demo/e2.T} (method Get has incompatible mut/scoped result qualifier)

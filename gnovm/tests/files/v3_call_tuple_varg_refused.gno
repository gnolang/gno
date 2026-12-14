// PKGPATH: gno.land/p/demo/v3ta2
// GNO: 0.10
package v3ta2

type T struct{ F int }

func g(a, b *T) (*T, *T) { return a, b }

func f(ps mut ...mut *T) { ps[1].F = 9 }

func leak(a, b *T) { f(g(a, b)) }

func main() {
	t := &T{F: 1}
	leak(t, t)
	println(t.F)
}

// Error:
// gno.land/p/demo/v3ta2/v3_call_tuple_varg_refused.gno:11:22-32: interrealm v3: cannot pass or assign read-only value of type *gno.land/p/demo/v3ta2.T where *gno.land/p/demo/v3ta2.T (mut) is required

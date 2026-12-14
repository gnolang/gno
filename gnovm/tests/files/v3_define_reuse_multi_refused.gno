// PKGPATH: gno.land/p/demo/v3dr2
// GNO: 0.10
package v3dr2

type T struct{ F int }

func two(ro *T) (*T, int) { return ro, 0 }

func leak(ro *T) {
	p := &T{}
	i := 0
loop:
	p.F = 9
	p, j := two(ro)
	_ = j
	i++
	if i < 2 {
		goto loop
	}
}

func main() {
	t := &T{F: 1}
	leak(t)
	println(t.F)
}

// Error:
// gno.land/p/demo/v3dr2/v3_define_reuse_multi_refused.gno:14:2-3: interrealm v3: cannot pass or assign read-only value of type *gno.land/p/demo/v3dr2.T where *gno.land/p/demo/v3dr2.T (mut) is required

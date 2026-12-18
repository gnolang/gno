// PKGPATH: gno.land/p/demo/v3dr1
// GNO: 0.10
package v3dr1

type T struct{ F int }

func leak(ro *T) {
	p := &T{}
	i := 0
loop:
	p.F = 9
	p, j := ro, i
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
// gno.land/p/demo/v3dr1/v3_define_reuse_refused.gno:12:2-3: interrealm v3: cannot pass or assign read-only value of type *gno.land/p/demo/v3dr1.T where *gno.land/p/demo/v3dr1.T (mut) is required

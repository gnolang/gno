// PKGPATH: gno.land/p/demo/arrk
// GNO: 0.10
package arrk

type T struct{ F int }

type S struct{ a [1]mut *T }

func leak(p *[1]mut *T) {
	for _, e := range *p {
		e.F = 9
	}
}
func main() { t := &T{}; leak(&[1]mut *T{t}); println(t.F) }

// Error:
// gno.land/p/demo/arrk/v3_arr_ro_range_refused.gno:11:3-6: gno 0.10: cannot mutate read-only reference e.F (requires mut qualifier)

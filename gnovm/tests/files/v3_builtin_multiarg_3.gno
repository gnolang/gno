// PKGPATH: gno.land/p/demo/v3bma3
// GNO: 0.10
package v3bma3

type T struct{ F int }

// copy checks forwarded element types: read-only into mut elements is refused.
func pair(d mut []mut *T, s []*T) (mut []mut *T, []*T) { return d, s }

func get(ro *T) mut *T {
	d := make([]mut *T, 1)
	copy(pair(d, []*T{ro}))
	return d[0]
}

func main() {
	t := &T{F: 1}
	get(t).F = 99
	println(t.F)
}

// Error:
// gno.land/p/demo/v3bma3/v3_builtin_multiarg_3.gno:12:2-25: interrealm v3: cannot pass or assign read-only value of type *gno.land/p/demo/v3bma3.T where *gno.land/p/demo/v3bma3.T (mut) is required

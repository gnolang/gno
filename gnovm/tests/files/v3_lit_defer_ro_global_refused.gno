// PKGPATH: gno.land/r/demo/v3litdeferroglobalrefused
// GNO: 0.10
package v3litdeferroglobalrefused

type Box struct{ V int }

var box = &Box{V: 1}

func bump(b mut *Box) { b.V++ }

func main(cur realm) {
	f := func() {
		defer bump(box)
	}
	f()
	_ = f // used as a value, so not inferred scoped
	println("V:", box.V)
}

// Error:
// gno.land/r/demo/v3litdeferroglobalrefused/v3_lit_defer_ro_global_refused.gno:13:9-18: gno 0.10: cannot pass or assign read-only value of type *gno.land/r/demo/v3litdeferroglobalrefused.Box where mut *gno.land/r/demo/v3litdeferroglobalrefused.Box is required

// PKGPATH: gno.land/r/demo/v3litroglobalrefused
// GNO: 0.10
package v3litroglobalrefused

type Box struct{ V int }

var box = &Box{V: 1}

func bump(b mut *Box) { b.V++ }

func main(cur realm) {
	f := func() { bump(box) }
	f()
	_ = f // used as a value, so not inferred scoped
	println("V:", box.V)
}

// Error:
// gno.land/r/demo/v3litroglobalrefused/v3_lit_ro_global_refused.gno:12:16-25: gno 0.10: cannot pass or assign read-only value of type *gno.land/r/demo/v3litroglobalrefused.Box where mut *gno.land/r/demo/v3litroglobalrefused.Box is required

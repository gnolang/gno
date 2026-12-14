// PKGPATH: gno.land/r/demo/zz3k4
// GNO: 0.10
package zz3k4

type Box struct{ V int }

var box = &Box{V: 1}

func bump(b mut *Box) { b.V++ }

func main(cur realm) {
	f := func() {
		defer bump(box)
	}
	f()
	println("V:", box.V)
}

// Error:
// gno.land/r/demo/zz3k4/zz3_k4.gno:13:9-18: interrealm v3: cannot pass or assign read-only value of type *gno.land/r/demo/zz3k4.Box where *gno.land/r/demo/zz3k4.Box (mut) is required

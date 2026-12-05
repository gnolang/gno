// PKGPATH: gno.land/r/demo/zz3k4b
// GNO: 0.10
package zz3k4b

type Box struct{ V int }

var box = &Box{V: 1}

func bump(b mut *Box) { b.V++ }

func main(cur realm) {
	func() { bump(box) }()
	println("V:", box.V)
}

// Error:
// gno.land/r/demo/zz3k4b/zz3_k4b.gno:12:11-20: interrealm v3: cannot pass or assign read-only value of type *gno.land/r/demo/zz3k4b.Box where *gno.land/r/demo/zz3k4b.Box (mut) is required

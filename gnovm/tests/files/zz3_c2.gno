// PKGPATH: gno.land/r/demo/zz3c2
// GNO: 0.10
package zz3c2

type Box struct{ V int }

func main(cur realm) {
	inc := func(b mut *Box) { b.V++ }
	nb := &Box{V: 5}
	inc(nb)
	println("nb:", nb.V)
}

// Error:
// gno.land/r/demo/zz3c2/zz3_c2.gno:8:9-35: interrealm v3: read-only func literal cannot take mut or scoped parameter b of type mut *gno.land/r/demo/zz3c2.Box (use scoped func)

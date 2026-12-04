// PKGPATH: gno.land/r/demo/zz4og2
// GNO: 0.10
package zz4og2

type Box struct{ V int }

type T struct{}

func (t *T) put(b mut *Box) { b.V++ }

type W interface{ put(b *Box) }

var saved = &Box{V: 1}

var t = &T{}

func main(cur realm) {
	var w W = t
	w.put(saved)
	println("box:", saved.V)
}

// Error:
// gno.land/r/demo/zz4og2/zz4o_g2.gno:18:6-13: interrealm v3: cannot satisfy non-mut interface gno.land/r/demo/zz4og2.W with *gno.land/r/demo/zz4og2.T because method put requires a mut receiver or takes a mut/scoped parameter (use mut gno.land/r/demo/zz4og2.W)

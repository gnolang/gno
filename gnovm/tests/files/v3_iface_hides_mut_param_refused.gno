// PKGPATH: gno.land/r/demo/v3ifacehidesmutparamrefused
// GNO: 0.10
package v3ifacehidesmutparamrefused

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
// gno.land/r/demo/v3ifacehidesmutparamrefused/v3_iface_hides_mut_param_refused.gno:18:6-13: interrealm v3: cannot satisfy interface gno.land/r/demo/v3ifacehidesmutparamrefused.W with *gno.land/r/demo/v3ifacehidesmutparamrefused.T because method put has incompatible mut/scoped parameter qualifier

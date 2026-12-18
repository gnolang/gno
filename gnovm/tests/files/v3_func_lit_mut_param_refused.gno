// PKGPATH: gno.land/r/demo/v3funclitmutparamrefused
// GNO: 0.10
package v3funclitmutparamrefused

type Box struct{ V int }

func main(cur realm) {
	inc := func(b mut *Box) { b.V++ }
	nb := &Box{V: 5}
	inc(nb)
	println("nb:", nb.V)
}

// Error:
// gno.land/r/demo/v3funclitmutparamrefused/v3_func_lit_mut_param_refused.gno:8:9-35: interrealm v3: read-only func literal cannot take mut or scoped parameter b of type mut *gno.land/r/demo/v3funclitmutparamrefused.Box (use scoped func)

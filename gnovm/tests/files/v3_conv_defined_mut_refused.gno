// PKGPATH: gno.land/r/demo/v3convdefmut
// GNO: 0.10
package v3convdefmut

type Box struct{ V int }

type MPtrs mut []mut *Box

var saved = &Box{V: 1}

func main(cur realm) {
	a := []*Box{saved}
	b := MPtrs(a)
	b[0].V = 99
}

// Error:
// gno.land/r/demo/v3convdefmut/v3_conv_defined_mut_refused.gno:13:7-15: interrealm v3: incompatible mut/scoped qualifiers assigning mut []*gno.land/r/demo/v3convdefmut.Box to gno.land/r/demo/v3convdefmut.MPtrs

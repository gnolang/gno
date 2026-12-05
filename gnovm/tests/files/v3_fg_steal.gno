// PKGPATH: gno.land/r/zzc/rn5steal
// GNO: 0.10
package rn5steal

type Counter struct{ N int }

var c = &Counter{}
var saved func()

func steal(cb scoped func()) func() {
	var g func() = cb
	return g
}

func main(cur realm) {
	saved = steal(func() { c.N += 10 })
	saved()
	println("N:", c.N)
}

// Error:
// gno.land/r/zzc/rn5steal/v3_fg_steal.gno:11:6-19: interrealm v3 (R2/R4): scoped value of type func() cannot escape its lexical call frame (var declaration g)

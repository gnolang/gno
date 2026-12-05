// PKGPATH: gno.land/r/zzc/rn5self
// GNO: 0.10
package rn5self

type Counter struct{ N int }

var c = &Counter{}
var saved func()

func each(cb scoped func())    { cb() }
func mk(p mut *Counter) func() { return func() { each(func() { p.N++ }) } }
func steal(cb scoped func()) func() {
	var g func() = cb
	return g
}

func main(cur realm) {
	saved = mk(c)
	saved()
	saved = steal(func() { c.N += 10 })
	saved()
	println("N:", c.N)
}

// Error:
// gno.land/r/zzc/rn5self/v3_fg_rn5self.gno:11:64-67: interrealm v3: cannot mutate read-only reference p<VPBlock(3,0)>.N (requires mut qualifier)

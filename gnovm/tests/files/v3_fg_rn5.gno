// PKGPATH: gno.land/r/zzc/rn5
// GNO: 0.10
package rn5

type Counter struct{ N int }

var c = &Counter{}
var saved func()

func each(cb scoped func())    { cb() }
func mk(p mut *Counter) func() { return func() { each(func() { p.N++ }) } }
func init()                                     { saved = mk(c) }
func Saved() func()                             { return saved }
func Each(cur realm, f func())                  { f() }
func N() int                                    { return c.N }

func main(cur realm) {
	println("N:", N())
}

// Error:
// gno.land/r/zzc/rn5/v3_fg_rn5.gno:11:64-67: interrealm v3: cannot mutate read-only reference p<VPBlock(3,0)>.N (requires mut qualifier)

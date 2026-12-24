// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

var n int
var saved mut func(x int, r realm)

func bump(cur realm) { n++ }
func set(cur realm)  { saved = func(x int, r realm) { bump(cross(r)) } }
func main(cur realm) { set(cross(cur)); saved(1, cur); println(n) }

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_realm_param.gno:9:32-71: gno 0.10: a mut func cannot take realm or scoped parameter r of type realm: it may be kept and called later

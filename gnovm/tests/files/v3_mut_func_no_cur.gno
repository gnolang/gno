// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func bad(cur realm) mut func() { return func() { println(cur) } }
func main(cur realm)           { bad(cross(cur))() }

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_cur.gno:5:58-61: gno 0.10: scoped value of type realm cannot escape its lexical call frame (closure capture of cur)

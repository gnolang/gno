// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func Set(cur realm, f mut func() int) {}
func main(cur realm)                  {}

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_exportparam.gno:5:1-41: gno 0.10: exported realm function/crossing signature Set cannot take mut parameter f of type mut func() int

// PKGPATH: gno.land/r/demo/mutfn
// GNO: 0.10
package mutfn

func counter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
func Get() mut func() int { return counter() }
func main(cur realm)      {}

// Error:
// gno.land/r/demo/mutfn/v3_mut_func_no_export.gno:9:1-47: gno 0.10: exported realm function/crossing signature Get cannot return mut type mut func() int

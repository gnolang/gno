// PKGPATH: gno.land/r/demo/v3namedro
// GNO: 0.10
package v3namedro

var gList = []int{1, 2}

// A named result that may hold a read-only slice stays read-only.
func get() (out []int) {
	if len(gList) == 0 {
		return nil
	}
	out = gList
	out[0] = 9
	return
}

func main(cur realm) {
	println(get())
}

// Error:
// gno.land/r/demo/v3namedro/v3_named_result_ro_refused.gno:13:2-8: interrealm v3: cannot mutate read-only reference out<VPBlock(1,0)>[(const (0 int))] (requires mut qualifier)

// PKGPATH: gno.land/r/demo/v3mutslicerefused
// GNO: 0.10
package v3mutslicerefused

func writeSlice(s []int) {
	s[0] = 9
}

func main(cur realm) {
	writeSlice([]int{1})
}

// Error:
// gno.land/r/demo/v3mutslicerefused/v3_mut_slice_refused.gno:6:2-6: interrealm v3: cannot mutate read-only reference s<VPBlock(1,0)>[(const (0 int))] (requires mut qualifier)

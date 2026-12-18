// PKGPATH: gno.land/r/demo/v3mutmaprefused
// GNO: 0.10
package v3mutmaprefused

func writeMap(m map[string]int) {
	m["k"] = 9
}

func main(cur realm) {
	writeMap(map[string]int{"k": 1})
}

// Error:
// gno.land/r/demo/v3mutmaprefused/v3_mut_map_refused.gno:6:2-8: interrealm v3: cannot mutate read-only reference m<VPBlock(1,0)>[(const ("k" string))] (requires mut qualifier)

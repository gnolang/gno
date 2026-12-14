// PKGPATH: gno.land/p/demo/v3bma2
// GNO: 0.10
package v3bma2

// delete checks the map of a forwarded multi-result argument.
func pm(m map[int]int, k int) (map[int]int, int) { return m, k }

func w(m map[int]int) {
	delete(pm(m, 1))
}

func main() {
	m := map[int]int{1: 1}
	w(m)
	println(len(m))
}

// Error:
// gno.land/p/demo/v3bma2/v3_builtin_multiarg_2.gno:9:2-18: interrealm v3: cannot mutate read-only reference pm<VPBlock(3,0)>(m<VPBlock(1,0)>, (const (1 int))) (requires mut qualifier)

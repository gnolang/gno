// PKGPATH: gno.land/p/demo/v3bma1
// GNO: 0.10
package v3bma1

// copy checks the destination of a forwarded multi-result argument.
func pair(d []int, s []int) ([]int, []int) { return d, s }

func w(ro []int) {
	copy(pair(ro, []int{7, 7}))
}

func main() {
	s := []int{1, 2}
	w(s)
	println(s[0], s[1])
}

// Error:
// gno.land/p/demo/v3bma1/v3_builtin_multiarg_1.gno:9:2-29: interrealm v3: cannot mutate read-only reference pair<VPBlock(3,0)>(ro<VPBlock(1,0)>, (const-type []int){(const (7 int)), (const (7 int))}) (requires mut qualifier)

// PKGPATH: gno.land/p/demo/v3bma4
// GNO: 0.10
package v3bma4

// The forwarded call of delete is checked like any other expression.
func w(ro []int, m mut map[int]int) {
	delete(func() (mut map[int]int, int) { ro[0] = 42; return m, 5 }())
}

func main() {
	s := []int{1}
	w(s, map[int]int{})
	println(s[0])
}

// Error:
// gno.land/p/demo/v3bma4/v3_builtin_multiarg_4.gno:7:41-46: interrealm v3: cannot mutate read-only reference ro<VPBlock(2,0)>[(const (0 int))] (requires mut qualifier)

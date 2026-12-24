// PKGPATH: gno.land/p/demo/v3mv2
// GNO: 0.10
package v3mv2

type Box struct{ X int }

func F(b any) int { return mut any(b).(mut *Box).X }

func main() { println(F(&Box{X: 1})) }

// Error:
// gno.land/p/demo/v3mv2/v3_mut_value_assert_refused.gno:7:32-49: gno 0.10: cannot perform mutable type assertion b.(mut *gno.land/p/demo/v3mv2.Box) on read-only interface any (requires mut any)

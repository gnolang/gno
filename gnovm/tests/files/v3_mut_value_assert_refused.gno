// PKGPATH: gno.land/p/demo/v3mv2
// GNO: 0.10
package v3mv2

type Box struct{ X int }

func F(b any) int { return mut any(b).(mut *Box).X }

func main() { println(F(&Box{X: 1})) }

// Error:
// gno.land/p/demo/v3mv2/v3_mut_value_assert_refused.gno:7:32-51: mut b<VPBlock(1,0)>.(mut *(typeval{gno.land/p/demo/v3mv2.Box})).X is not a type: mut qualifies a type, not a value

// TypeCheckError:
// gno.land/p/demo/v3mv2/v3_mut_value_assert_refused.gno:7:32: mut any(b).(*Box).X is not a type: mut qualifies a type, not a value

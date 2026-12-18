// PKGPATH: gno.land/p/demo/v3mv1
// GNO: 0.10
package v3mv1

type B struct{ V int }
type H struct{ B *B }

func main() {
	h := &H{B: &B{}}
	x := mut h.B
	x.V = 5
	println(h.B.V)
}

// Error:
// gno.land/p/demo/v3mv1/v3_mut_value_refused.gno:10:11-14: mut h<VPBlock(1,0)>.B is not a type: mut qualifies a type, not a value

// TypeCheckError:
// gno.land/p/demo/v3mv1/v3_mut_value_refused.gno:10:11: mut h.B is not a type: mut qualifies a type, not a value

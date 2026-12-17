// PKGPATH: gno.land/p/demo/v3np2
// GNO: 0.10
package v3np2

// `var s []int = nil` is fresh only for the nil literal, not a parameter.
func H(nil []int) { var s []int = nil; s[0] = 2 }

func main() {}

// Error:
// gno.land/p/demo/v3np2/v3_nil_param_slice_refused.gno:6:40-44: interrealm v3: cannot mutate read-only reference s<VPBlock(1,1)>[(const (0 int))] (requires mut qualifier)

// TypeCheckError:
// gno.land/p/demo/v3np2/v3_nil_param_slice_refused.gno:6:8: builtin identifiers cannot be shadowed: nil

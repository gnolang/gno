// PKGPATH: gno.land/p/demo/v3np1
// GNO: 0.10
package v3np1

type Box struct{ X int }

// A parameter named nil is not the nil literal: m stays read-only.
func F(nil *Box) { var m mut *Box = nil; m.X = 1 }

func main() {}

// Error:
// gno.land/p/demo/v3np1/v3_nil_param_ptr_refused.gno:8:24-40: interrealm v3: cannot pass or assign read-only value of type *gno.land/p/demo/v3np1.Box where *gno.land/p/demo/v3np1.Box (mut) is required

// TypeCheckError:
// gno.land/p/demo/v3np1/v3_nil_param_ptr_refused.gno:8:8: builtin identifiers cannot be shadowed: nil

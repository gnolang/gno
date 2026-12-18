// PKGPATH: gno.land/r/demo/v3icb6
// GNO: 0.10
package v3icb6

// The callback would hand another lent callback to its caller.
type It interface {
	Each(cb scoped func() scoped func())
}

func Use(t It) {}

func main(cur realm) {}

// Error:
// gno.land/r/demo/v3icb6/v3_iface_cb_scoped_result_refused.gno:10:1-18: interrealm v3: non-mut interface method Each cannot take mut or scoped parameter cb of type scoped func() scoped func() (use mut interface)

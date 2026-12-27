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
// gno.land/r/demo/v3icb6/v3_iface_cb_scoped_result_refused.gno:10:1-18: gno 0.10: read-only interface method Each cannot take parameter cb of type scoped func() scoped func() (mark the method mut, or use a mut interface)

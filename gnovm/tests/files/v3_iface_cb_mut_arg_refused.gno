// PKGPATH: gno.land/r/demo/v3icb4
// GNO: 0.10
package v3icb4

type T struct{ F int }

// The callback would receive a writable reference.
type It interface {
	Each(cb scoped func(p mut *T))
}

func use(t It) { t.Each(func(p mut *T) {}) }

func main(cur realm) {}

// Error:
// gno.land/r/demo/v3icb4/v3_iface_cb_mut_arg_refused.gno:12:1-45: interrealm v3: non-mut interface method Each cannot take mut or scoped parameter cb of type scoped func(mut *gno.land/r/demo/v3icb4.T) (use mut interface)

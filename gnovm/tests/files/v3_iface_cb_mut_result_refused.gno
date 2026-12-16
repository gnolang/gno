// PKGPATH: gno.land/r/demo/v3icb5
// GNO: 0.10
package v3icb5

type T struct{ F int }

// The callback would hand a writable reference to its caller.
type It interface {
	Each(cb scoped func() mut *T)
}

var st = &T{}

func use(t It) { t.Each(func() mut *T { return st }) }

func main(cur realm) {}

// Error:
// gno.land/r/demo/v3icb5/v3_iface_cb_mut_result_refused.gno:14:1-55: interrealm v3: non-mut interface method Each cannot take mut or scoped parameter cb of type scoped func() mut *gno.land/r/demo/v3icb5.T (use mut interface)

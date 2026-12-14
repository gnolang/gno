// PKGPATH: gno.land/r/demo/v3icb8
// GNO: 0.10
package v3icb8

type It interface {
	Each(cb scoped func(int))
}

type K struct{}

// Each may keep cb: its parameter is not scoped.
func (K) Each(cb func(int)) { cb(1) }

func main(cur realm) {
	var t It = K{}
	t.Each(func(i int) {})
}

// Error:
// gno.land/r/demo/v3icb8/v3_iface_cb_plain_func_concrete_refused.gno:15:6-16: interrealm v3: cannot satisfy interface gno.land/r/demo/v3icb8.It with gno.land/r/demo/v3icb8.K because method Each has incompatible mut/scoped parameter qualifier

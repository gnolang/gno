// PKGPATH: gno.land/r/demo/v3icb9
// GNO: 0.10
package v3icb9

type it interface {
	each(cb scoped func(int))
}

type L struct{}

func (L) each(cb scoped func(int)) { cb(1) }

var n int

func main(cur realm) {
	var t it = L{}
	f := t.each
	// Called through a function value, the callback is read-only.
	f(func(i int) { n += i })
}

// Error:
// gno.land/r/demo/v3icb9/v3_iface_cb_method_value_refused.gno:19:18-19: interrealm v3: cannot mutate package global n in read-only or post-init /p/ mode

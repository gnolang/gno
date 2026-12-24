// PKGPATH: gno.land/r/demo/v3icb7
// GNO: 0.10
package v3icb7

type it interface {
	mut each(cb scoped func(int))
}

type L struct{ calls int }

func (l mut *L) each(cb scoped func(int)) { l.calls++; cb(1) }

func main(cur realm) {
	// each writes its receiver: through a plain interface it runs read-only.
	var t it = &L{}
	t.each(func(i int) {})
}

// Error:
// gno.land/r/demo/v3icb7/v3_iface_cb_mut_recv_refused.gno:16:2-24: gno 0.10: cannot call mut method each on read-only gno.land/r/demo/v3icb7.it (requires mut gno.land/r/demo/v3icb7.it)

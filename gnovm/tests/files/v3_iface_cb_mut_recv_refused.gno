// PKGPATH: gno.land/r/demo/v3icb7
// GNO: 0.10
package v3icb7

type it interface {
	each(cb scoped func(int))
}

type L struct{ calls int }

func (l mut *L) each(cb scoped func(int)) { l.calls++; cb(1) }

func main(cur realm) {
	// each writes its receiver, so a plain interface cannot hold L.
	var t it = &L{}
	t.each(func(i int) {})
}

// Error:
// gno.land/r/demo/v3icb7/v3_iface_cb_mut_recv_refused.gno:15:6-17: interrealm v3: cannot satisfy non-mut interface gno.land/r/demo/v3icb7.it with *gno.land/r/demo/v3icb7.L because method each requires a mut receiver or takes a mut/scoped parameter (use mut gno.land/r/demo/v3icb7.it)

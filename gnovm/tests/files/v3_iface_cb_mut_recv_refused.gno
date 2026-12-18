// PKGPATH: gno.land/r/demo/v3icb7
// GNO: 0.10
package v3icb7

type it interface {
	each(cb scoped func(int))
}

type L struct{ calls int }

func (l mut *L) each(cb scoped func(int)) { l.calls++; cb(1) }

func main(cur realm) {
	// each writes its receiver: through a plain interface it runs read-only.
	var t it = &L{}
	t.each(func(i int) {})
}

// Error:
// method each was called through plain interface gno.land/r/demo/v3icb7.it, so it runs read-only (take it as mut gno.land/r/demo/v3icb7.it): l<VPBlock(1,0)>.calls

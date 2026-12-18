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
// cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): l<VPBlock(1,0)>.calls

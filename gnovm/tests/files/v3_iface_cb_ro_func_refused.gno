// PKGPATH: gno.land/r/demo/v3icb2
// GNO: 0.10
package v3icb2

type It interface {
	Each(cb scoped func(int))
}

var n int

// Use is not crossing, so its callback is read-only like its body.
func Use(t It) {
	t.Each(func(i int) { n += i })
}

func main(cur realm) {}

// Error:
// gno.land/r/demo/v3icb2/v3_iface_cb_ro_func_refused.gno:13:23-24: gno 0.10: cannot mutate realm global n in a read-only function (add cur realm parameter or pass mut data)

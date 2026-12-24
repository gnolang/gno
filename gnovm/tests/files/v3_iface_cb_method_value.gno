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
	// The call checks the method it enters, so the callback may write.
	f(func(i int) { n += i })
	println(n)
}

// Output:
// 1

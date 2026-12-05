// PKGPATH: gno.land/r/demo/v3r21getmutsw
// GNO: 0.10
package v3r21getmutsw

import "filetests/extern/v3lnd"

var box = &v3lnd.Box{V: 1}

func touch(f scoped func()) {
	v3lnd.LaunderSwitch(box)
	f()
}

var hook func(scoped func())

func init() { hook = touch }

func Hook() func(scoped func())             { return hook }
func Each(cur realm, f func(scoped func())) { f(func() {}) }

// The switch form of v3_r2_1_getmut_launder: `case mut *Box` does not match.
func main(cur realm) {
	Each(cur, Hook())
	println(box.V)
}

// Output:
// no mut match
// 1

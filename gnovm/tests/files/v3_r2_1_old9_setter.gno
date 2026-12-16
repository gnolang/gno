// PKGPATH: gno.land/r/demo/v3r21old9
// GNO: 0.10
package v3r21old9

import "gno.land/p/demo/tests/lendboxlib"

var box = &lendboxlib.Box{N: 1}
var directBox = &lendboxlib.Box{N: 10}

func touch(f scoped func()) {
	lendboxlib.Bump(box)
	f()
}

func directTouch(b mut *lendboxlib.Box, cb scoped func()) {
	b.N += 5
	cb()
}

var hook func(scoped func())

func init() { hook = touch }

func Hook() func(scoped func())             { return hook }
func Each(cur realm, f func(scoped func())) { f(func() {}) }

func main(cur realm) {
	directTouch(directBox, func() { directBox.N += 7 })
	println("direct:", directBox.N)
	Each(cur, Hook())
}

// Error:
// gno.land/r/demo/v3r21old9/v3_r2_1_old9_setter.gno:24:1-60: interrealm v3 (Law B2): function/crossing signature Hook cannot return scoped type func(scoped func())

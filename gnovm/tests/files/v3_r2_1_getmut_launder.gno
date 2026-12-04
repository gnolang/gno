// PKGPATH: gno.land/r/demo/v3r21getmut
// GNO: 0.10
package v3r21getmut

import "filetests/extern/v3lnd"

var box = &v3lnd.Box{V: 1}
var directBox = &v3lnd.Box{V: 10}

func touch(f scoped func()) {
	v3lnd.Launder(box)
	f()
}

func directTouch(b mut *v3lnd.Box, cb scoped func()) {
	b.V += 5
	cb()
}

var hook func(scoped func())

func init() { hook = touch }

func Hook() func(scoped func())             { return hook }
func Each(cur realm, f func(scoped func())) { f(func() {}) }

func main(cur realm) {
	directTouch(directBox, func() { directBox.V += 7 })
	println("direct:", directBox.V)
	Each(cur, Hook())
}

// Output:
// direct: 22

// Error:
// interrealm v3: cannot assert mut *filetests/extern/v3lnd.Box: object is owned by another realm

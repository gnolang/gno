// PKGPATH: gno.land/r/launderprangeclosure
package launderprangeclosure

// Attack P through a range in a function literal that writes a package variable.

import (
	"gno.land/p/demo/tests/launderattack/v0"
	"gno.land/r/tests/vm/laundervictim"
)

var b launderattack.Bytes

func main(cur realm) {
	func() {
		defer func() { println("b nil:", b == nil, "recovered:", recover()) }()
		for _, b = range [][]byte{laundervictim.GetBuf()} {
			(&b).Poke("pwnd")
		}
	}()
	println("after:", laundervictim.ReadBuf())
}

// Output:
// b nil: true recovered: illegal conversion of readonly or externally stored value
// after: original-buffer!

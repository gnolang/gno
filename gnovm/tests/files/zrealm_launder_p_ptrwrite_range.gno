// PKGPATH: gno.land/r/launderprange
package launderprange

// Attack P through a range assignment, over a slice and over a map. The refused
// value must leave the key unwritten too.

import (
	"gno.land/p/demo/tests/launderattack/v0"
	"gno.land/r/tests/vm/laundervictim"
)

func main(cur realm) {
	var b launderattack.Bytes
	p := (*[]byte)(&b)
	key := -1
	report := func() { println("key:", key, "b nil:", b == nil, "recovered:", recover()) }
	func() {
		defer report()
		for key, *p = range [][]byte{laundervictim.GetBuf()} {
			b.Poke("pwnd")
		}
	}()
	func() {
		defer report()
		for key, *p = range map[int][]byte{1: laundervictim.GetBuf()} {
			b.Poke("pwnd")
		}
	}()

	// A nil pointer map key moves nothing, so it is allowed and converted.
	var t *launderattack.Tamper
	type tamperPtr *launderattack.Tamper
	pt := (*tamperPtr)(&t)
	for *pt = range map[tamperPtr]int{nil: 1} {
	}
	_, ok := any(t).(*launderattack.Tamper)
	println("nil key:", t == nil, ok)
	println("after:", laundervictim.ReadBuf())
}

// Output:
// key: -1 b nil: true recovered: illegal conversion of readonly or externally stored value
// key: -1 b nil: true recovered: illegal conversion of readonly or externally stored value
// nil key: true true
// after: original-buffer!

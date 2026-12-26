// PKGPATH: gno.land/r/launderp
package launderp

// Attack P: TYPE-PUNNING LAUNDER through a converted pointer.
//
// As attack O, but the victim's stored []byte reaches the /p/-declared Bytes
// variable by a write through a *[]byte converted from *Bytes. The write is the
// conversion launderattack.Bytes(buf) and must be refused as that is by Case 1
// in convertValue. Restoring b's declared type without the check would hand
// Poke the victim's buffer.

import (
	"gno.land/p/demo/tests/launderattack/v0"
	"gno.land/r/tests/vm/laundervictim"
)

// try reports whether writing the victim's buffer through p is refused.
func try(p *[]byte) {
	defer func() { println("recovered:", recover()) }()
	*p = laundervictim.GetBuf()
}

func main(cur realm) {
	var b launderattack.Bytes
	p := (*[]byte)(&b)
	try(p)
	println("refused write left b nil:", b == nil)

	// A struct field and an array element. Were the write to leave a []byte in
	// the variable, declaring y from it would relabel the victim's buffer.
	var s struct{ F launderattack.Bytes }
	try((*[]byte)(&s.F))
	var a [1]launderattack.Bytes
	try((*[]byte)(&a[0]))
	for _, e := range []launderattack.Bytes{b, s.F, a[0]} {
		var y launderattack.Bytes = e
		y.Poke("ZZZZ")
	}
	println("after:", laundervictim.ReadBuf())

	*p, _ = laundervictim.GetBuf(), 0
	b.Poke("pwnd")
	println("after:", laundervictim.ReadBuf())
}

// Output:
// recovered: illegal conversion of readonly or externally stored value
// refused write left b nil: true
// recovered: illegal conversion of readonly or externally stored value
// recovered: illegal conversion of readonly or externally stored value
// after: original-buffer!

// Error:
// illegal conversion of readonly or externally stored value

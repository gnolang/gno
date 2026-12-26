// PKGPATH: gno.land/r/launderp
package launderp

// Attack P: TYPE-PUNNING LAUNDER through a pointer converted too early.
//
// `(*launderattack.Bytes)(&b)` is fine while b is nil. Filling b with the
// victim's stored buffer afterwards converts nothing, so the refusal comes
// where the pointer is read: a method call, an interface call or `*p`.

import (
	"gno.land/p/demo/tests/launderattack/v0"
	"gno.land/r/tests/vm/laundervictim"
)

type poker interface{ Poke(string) }

func filled() *launderattack.Bytes {
	var b []byte
	p := (*launderattack.Bytes)(&b)
	b = laundervictim.GetBuf()
	return p
}

func try(name string, f func()) {
	defer func() { println(name, recover()) }()
	f()
}

func main(cur realm) {
	try("method:", func() { filled().Poke("pwnd") })
	try("interface:", func() { poker(filled()).Poke("pwnd") })
	try("star:", func() { b := *filled(); b.Poke("pwnd") })
	println("after:", laundervictim.ReadBuf())

	// The realm's own data is unaffected.
	var own []byte
	p := (*launderattack.Bytes)(&own)
	own = []byte("mine")
	p.Poke("ours")
	println("own:", string(own), string(*p))
}

// Output:
// method: illegal conversion of readonly or externally stored value
// interface: illegal conversion of readonly or externally stored value
// star: illegal conversion of readonly or externally stored value
// after: original-buffer!
// own: ours ours

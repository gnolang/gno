package main

import "gno.land/p/demo/tests/launderattack/v0"

// Two declared types can share a name and still be different types: the write
// must tell them apart by package and by where they are declared.

type Bytes []byte

func main() {
	type F string
	var f F
	{
		type F string
		*(*F)(&f) = "x"
		_, ok := any(f).(F)
		println("inner F:", ok)
	}
	_, ok := any(f).(F)
	println("outer F:", ok)

	var b launderattack.Bytes
	*(*Bytes)(&b) = Bytes("abc")
	_, ok = any(b).(launderattack.Bytes)
	println("other package's Bytes:", ok)
}

// Output:
// inner F: false
// outer F: true
// other package's Bytes: true

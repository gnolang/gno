package main

// A legal cycle through E's length: A may be built only after E, but
// still before E's length takes B's TypeID.

type E [len([1]bool{B(nil) == nil})]int
type B = *A
type A = struct{ p *E }

func main() {
	var a A
	var i any = B(&a)
	_, ok := i.(*A)
	println(len(E{}), ok)
}

// Output:
// 1 true

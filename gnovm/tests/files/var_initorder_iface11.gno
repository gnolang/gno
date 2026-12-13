package main

// x's initializer reaches x itself, but only through a call on an interface.
// That is not a reference, so this is not an initialization cycle: gc and
// go/types accept it, and so must Gno. M reads x's zero value.

type I interface{ M() int }

type T struct{}

func (T) M() int { return x + 1 }

var x = I(T{}).M()

func main() { println(x) }

// Output:
// 1

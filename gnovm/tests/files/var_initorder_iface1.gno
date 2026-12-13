package main

// Issue gnolang/gno#6625, scalar case. A call through an interface is not a
// reference for initialization order (Go spec, "Package initialization"), so
// a is initialized before j and reads j's zero value. go/types and types2
// order a before j, and gc built with -gcflags=all='-N -l' prints "0 42".
// Default gc prints "42 42" only because its static-init optimizer inlines
// f and emits j = 42 as static data at compile time, set before any
// initializer runs.

type I interface{ M() int }

type T struct{}

func (T) M() int { return j }

func f() int { return 42 }

var a = I(T{}).M()

var j = f()

func main() { println(a, j) }

// Output:
// 0 42

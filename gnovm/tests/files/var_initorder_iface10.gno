package main

// Where gc, go/types and Gno already agree that the method is a dependency:
// the method is selected on a concrete type (a call, a method expression,
// a method value), so the initializers run after j.

type I interface{ M() int }

type T struct{}

func (T) M() int { return j }

func f() int {
	println("init j")
	return 42
}

var a = T{}.M()

var b = T.M(T{})

var c = T{}.M

var d = c()

var e = I(T{})

var j = f()

func main() { println(a, b, d, e.M()) }

// Output:
// init j
// 42 42 42 42

package main

// Embedded interface: M is promoted from I into J; calling it through J is
// still a call through an interface.

type I interface{ M() int }

type J interface {
	I
	N() int
}

type T struct{}

func (T) M() int { return j }

func (T) N() int { return 0 }

func f() int {
	println("init j")
	return 42
}

var a = J(T{}).M()

var j = f()

func main() { println(a, j) }

// Output:
// init j
// 0 42

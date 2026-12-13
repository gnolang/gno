package main

// Initializers with side effects: gc cannot initialize j statically, so
// every gc build, go/types and Gno run a before j. The call through I does
// not make a depend on j.

type I interface{ M() int }

type T struct{}

func (T) M() int { return j }

func f() int {
	println("init j")
	return 42
}

func g(x int) int {
	println("init a")
	return x
}

var a = g(I(T{}).M())

var j = f()

func main() { println(a, j) }

// Output:
// init a
// init j
// 0 42

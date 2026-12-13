package main

// Pointer receiver: (*T).M is reached only through the interface, so a does
// not depend on j.

type I interface{ M() int }

type T struct{ k int }

func (t *T) M() int { return t.k + j }

func f() int {
	println("init j")
	return 42
}

var a = I(&T{k: 1}).M()

var j = f()

func main() { println(a, j) }

// Output:
// init j
// 1 42

package main

// A method value taken from an interface (I(T{}).M, not called) is not a
// reference to T.M either. a calls it later, before j is initialized.

type I interface{ M() int }

type T struct{}

func (T) M() int { return j }

func f() int {
	println("init j")
	return 42
}

var mv = I(T{}).M

var a = mv()

var j = f()

func main() { println(a, j, mv()) }

// Output:
// init j
// 0 42 42

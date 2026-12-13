package main

// An interface held in a package variable: a depends on i (declared after
// it), so i is initialized first, but not on j, which T.M reads.

type I interface{ M() int }

type T struct{}

func (T) M() int { return j }

func f() int {
	println("init j")
	return 42
}

func mkI() I {
	println("init i")
	return T{}
}

var a = i.M()

var i I = mkI()

var j = f()

func main() { println(a, j) }

// Output:
// init i
// init j
// 0 42

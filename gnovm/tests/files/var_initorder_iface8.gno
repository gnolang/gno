package main

// A chain across several types, each hop through an interface: T1.M calls
// T2.N through J, which calls T3.O through K, which reads j. No hop is a
// reference, so a does not depend on j.

type I interface{ M() int }

type J interface{ N() int }

type K interface{ O() int }

type (
	T1 struct{}
	T2 struct{}
	T3 struct{}
)

func (T1) M() int { return J(T2{}).N() + 1 }

func (T2) N() int { return K(T3{}).O() + 1 }

func (T3) O() int { return j }

func f() int {
	println("init j")
	return 40
}

var a = I(T1{}).M()

var j = f()

func main() { println(a, j, I(T1{}).M()) }

// Output:
// init j
// 2 40 42

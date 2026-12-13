package main

// Several implementers of I, each reading a different later variable through
// the interface: none of them is a dependency of sum.

type I interface{ M() int }

type (
	A struct{}
	B struct{}
)

func (A) M() int { return x }

func (B) M() int { return y }

func val(name string, v int) int {
	println("init", name)
	return v
}

var impls = []I{A{}, B{}}

var sum = total()

func total() int {
	t := 0
	for _, i := range impls {
		t += i.M()
	}
	return t
}

var x = val("x", 1)

var y = val("y", 2)

func main() { println(sum, total()) }

// Output:
// init x
// init y
// 0 3

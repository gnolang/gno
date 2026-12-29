package main

type I interface{ M() }

type T struct{}

var i I = T{}

// The methods of T are declared after this assertion.
var t = i.(T)

func (T) M() { println("M") }

func main() {
	t.M()
}

// Output:
// M

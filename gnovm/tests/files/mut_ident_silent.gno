package main

type Inner struct{}

func (Inner) Hello() string { return "hi" }

type Outer struct {
	mut Inner
}

func main() {
	var o any = Outer{}
	_, ok := o.(interface{ Hello() string })
	println("promoted:", ok)
}

// Output:
// promoted: false

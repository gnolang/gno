package main

type Inner struct{ v int }

func (Inner) Name() string { return "inner" }

type S struct {
	mut Inner
	x   string
}

type Namer interface{ Name() string }

func main() {
	var s any = S{x: "a"}
	_, ok := s.(Namer)
	println(ok)
}

// Output:
// false

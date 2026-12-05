package main

type S struct {
	mut int
	x   string
}

func main() {
	s := S{1, "a"}
	println(s.x)
}

// Output:
// a

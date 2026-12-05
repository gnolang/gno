package main

type S struct {
	mut int
}

func main() {
	s := S{mut: 3}
	println(s.mut)
}

// Output:
// 3

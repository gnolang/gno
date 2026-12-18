package main

type T struct{ n int }

func check(x interface{}) {
	x.(T).n = 1
}

func main() {}

// Error:
// main/addressable_assertion_field_err.gno:6:2-13: cannot assign to x<VPBlock(1,0)>.(typeval{main.T}).n

// TypeCheckError:
// main/addressable_assertion_field_err.gno:6:2: cannot assign to x.(T).n (neither addressable nor a map index expression)

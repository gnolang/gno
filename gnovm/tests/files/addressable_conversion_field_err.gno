package main

type T struct{ n int }

func check(x T) {
	T(x).n = 1
}

func main() {}

// Error:
// main/addressable_conversion_field_err.gno:6:2-12: cannot assign to x<VPBlock(1,0)>.n

// TypeCheckError:
// main/addressable_conversion_field_err.gno:6:2: cannot assign to T(x).n (neither addressable nor a map index expression)

package main

func main() {
	s := "abcdef"
	println(s[1:3:3])
}

// Error:
// main/slice_string_max_err.gno:5:10-18: invalid operation: 3-index slice of string

// TypeCheckError:
// main/slice_string_max_err.gno:5:16: invalid operation: 3-index slice of string

package main

func main() {
	defer make([]int, 1)
}

// Error:
// main/defer_make.gno:4:8-22: defer discards result of make

// TypeCheckError:
// main/defer_make.gno:4:8: defer discards result of make([]int, 1) (value of type []int)

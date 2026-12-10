package main

func main() {
	_ = make([]int, int256(5), int256(3))
}

// Error:
// main/err_make_lencap.gno:4:6-39: invalid argument: len larger than cap in make([]int)

// TypeCheckError:
// main/err_make_lencap.gno:4:18: invalid argument: length and capacity swapped

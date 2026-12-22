package main

func main() {
	const c int8 = 100
	const d = c * 2
	println(1)
}

// Error:
// main/const_ovf_unused.gno:5:12-17: c * 2 (constant 200 of type int8) overflows int8

// TypeCheckError:
// main/const_ovf_unused.gno:5:12: c * 2 (constant 200 of type int8) overflows int8

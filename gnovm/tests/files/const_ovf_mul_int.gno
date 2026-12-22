package main

func main() {
	const a int = 1 << 62
	println(a * 2)
}

// Error:
// main/const_ovf_mul_int.gno:5:10-15: a * 2 (constant 9223372036854775808 of type int) overflows int

// TypeCheckError:
// main/const_ovf_mul_int.gno:5:10: a * 2 (constant 9223372036854775808 of type int) overflows int

package main

const big float64 = 1e300

func main() {
	println(big * big)
}

// Error:
// main/const_ovf_mul_float64.gno:6:10-19: big * big (constant 1e+600 of type float64) overflows float64

// TypeCheckError:
// main/const_ovf_mul_float64.gno:6:10: big * big (constant 1e+600 of type float64) overflows float64

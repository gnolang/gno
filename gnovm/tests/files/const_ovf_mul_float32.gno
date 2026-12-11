package main

func main() {
	const f float32 = 3.4e38
	println(f * 10)
}

// Error:
// main/const_ovf_mul_float32.gno:5:10-16: f * 10 (constant 3.4e+39 of type float32) overflows float32

// TypeCheckError:
// main/const_ovf_mul_float32.gno:5:10: f * 10 (constant 3.4e+39 of type float32) overflows float32

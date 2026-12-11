package main

type F float32

func main() {
	const f F = 3.4e38
	println(f * 2)
}

// Error:
// main/const_ovf_mul_float32_named.gno:7:10-15: f * 2 (constant 6.8e+38 of float32 type F) overflows float32

// TypeCheckError:
// main/const_ovf_mul_float32_named.gno:7:10: f * 2 (constant 6.8e+38 of float32 type F) overflows float32

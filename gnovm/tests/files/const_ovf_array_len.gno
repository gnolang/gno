package main

func main() {
	const n uint8 = 200
	var a [n + 100]int
	println(len(a))
}

// Error:
// main/const_ovf_array_len.gno:5:9-16: n + 100 (constant 300 of type uint8) overflows uint8

// TypeCheckError:
// main/const_ovf_array_len.gno:5:9: n + 100 (constant 300 of type uint8) overflows uint8

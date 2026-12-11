package main

func main() {
	const a uint8 = 255
	var x int
	switch x {
	case int(a + 1):
		println(1)
	}
}

// Error:
// main/const_ovf_switch_uint8.gno:7:11-16: a + 1 (constant 256 of type uint8) overflows uint8

// TypeCheckError:
// main/const_ovf_switch_uint8.gno:7:11: a + 1 (constant 256 of type uint8) overflows uint8

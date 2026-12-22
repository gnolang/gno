package main

func check(x int) {
	int(x)++
}

func main() {}

// Error:
// main/addressable_conversion_inc_err.gno:4:2-10: cannot assign to x<VPBlock(1,0)>

// TypeCheckError:
// main/addressable_conversion_inc_err.gno:4:2: cannot assign to int(x) (neither addressable nor a map index expression)

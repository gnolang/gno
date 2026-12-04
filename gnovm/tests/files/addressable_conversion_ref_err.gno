package main

func check(x int) {
	_ = &int(x)
}

func main() {}

// Error:
// main/addressable_conversion_ref_err.gno:4:6-13: invalid operation: cannot take address of x<VPBlock(1,0)> (value of type int)

// TypeCheckError:
// main/addressable_conversion_ref_err.gno:4:7: invalid operation: cannot take address of int(x) (value of type int)

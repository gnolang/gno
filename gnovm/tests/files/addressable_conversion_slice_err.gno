package main

type A [3]int

func check(a A) {
	_ = A(a)[:]
}

func main() {}

// Error:
// main/addressable_conversion_slice_err.gno:6:6-13: invalid operation: a<VPBlock(1,0)> (slice of unaddressable value)

// TypeCheckError:
// main/addressable_conversion_slice_err.gno:6:6: cannot slice unaddressable value A(a) (value of array type A)

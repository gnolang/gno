package main

// Current behavior, recorded so a later change flips it on purpose.
// An untyped rune constant is not range-checked (#6389, #6390).
// Go rejects the println; gno prints the product.
func main() {
	const r = 'a' * 100000000
	println(r)
}

// Output:
// 9700000000

// TypeCheckError:
// main/const_untyped_rune_mul.gno:8:10: cannot use r (untyped rune constant 9700000000) as rune value in argument to built-in println (overflows)

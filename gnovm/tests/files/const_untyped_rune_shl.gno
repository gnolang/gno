package main

// Current behavior, recorded so a later change flips it on purpose.
// Go accepts this and prints 97. The untyped rune is not kept exact
// (#6389, #6390), so the shift still fails on the existing path.
func main() {
	const r = 'a' << 40
	println(r >> 40)
}

// Error:
// main/const_untyped_rune_shl.gno:6:1-9:2: constant overflows

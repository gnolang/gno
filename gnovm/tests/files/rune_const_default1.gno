package main

// An untyped rune past int32 stays a rune with an untyped integer, so
// C + 1 defaults to rune and overflows, as in Go.

const C = 'a' << 40

var V = C + 1

func main() {
	println(V)
}

// Error:
// main/rune_const_default1.gno:8:5-14: constant 106652627894273 overflows rune

// TypeCheckError:
// main/rune_const_default1.gno:8:9: cannot use C + 1 (untyped rune constant 106652627894273) as rune value in variable declaration (overflows)

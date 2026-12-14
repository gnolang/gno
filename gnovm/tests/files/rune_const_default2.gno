package main

// A rune past int32 beside a non-constant shift takes its default type.

const C = 'a' << 40

var s uint = 2

func main() {
	x := 1<<s + C
	println(x)
}

// Error:
// main/rune_const_default2.gno:10:2-15: constant 106652627894272 overflows rune

// TypeCheckError:
// main/rune_const_default2.gno:10:14: C (untyped rune constant 106652627894272) overflows rune

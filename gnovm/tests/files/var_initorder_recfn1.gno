package main

// Mutually recursive functions: b = g(1) reaches y through f, which g calls.
// Walking a first visits f, then g while f is still in progress; g's deps
// must still include y. Go order: x, y, a, b.

func f(n int) int {
	if n == 0 {
		return y
	}
	return g(n - 1)
}

func g(n int) int {
	if n == 0 {
		return x
	}
	return f(n - 1)
}

var a = f(1)

var b = g(1)

var x = 1

var y = 2

func main() { println(a, b, x, y) }

// Output:
// 1 2 1 2

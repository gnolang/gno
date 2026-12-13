package main

// Three mutually recursive functions, each reading its own variable. Any
// entry into the cycle depends on all three variables, whichever function
// the walk enters first. The walk enters at f (from a) and meets h while f
// and g are in progress; b = h(1) must still wait for x, not only z.

func f(n int) int {
	if n == 0 {
		return x
	}
	return g(n - 1)
}

func g(n int) int {
	if n == 0 {
		return y
	}
	return h(n - 1)
}

func h(n int) int {
	if n == 0 {
		return z
	}
	return f(n - 1)
}

var a = f(2)

var b = h(1)

var c = g(2)

var z = val("z", 3)

var x = val("x", 1)

var y = val("y", 2)

func val(name string, v int) int {
	println("init", name)
	return v
}

func main() { println(a, b, c) }

// Output:
// init z
// init x
// init y
// 3 1 1

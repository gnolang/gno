package main

// A local type shadows a package type that earlier declarations in the
// same block name; those must still resolve to the package type.

type T struct{ a int }

func main() {
	var x T
	type T int
	var y T = 2
	println(x.a, int(y))
}

// Output:
// 0 2

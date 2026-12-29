package main

func f(b bool) (r int) {
	r = 1
	{
		if b {
			return
		}
		// Declared after the return, so r is not shadowed there.
		r := 2
		_ = r
	}
	func() {
		r := 3
		_ = r
		return
	}()
	return
}

// A switch clause and an if case see the names of their init statement.
func g(b bool) (n int, err error) {
	switch n = 4; {
	case b:
		return
	}
	if n = 5; b {
		return
	} else {
		return
	}
}

func main() {
	println(f(true), f(false))
	println(g(true))
	println(g(false))
}

// Output:
// 1 1
// 4 undefined
// 5 undefined

package main

type I interface{ M() }

type T struct{}

func main() {
	var i I
	_, ok := i.(T)
	println(ok)
}

// Error:
// main/typeassert_impossible.gno:9:11-16: impossible type assertion: main.T does not implement main.I (missing method M)

// TypeCheckError:
// main/typeassert_impossible.gno:9:11: impossible type assertion: i.(T)
// 	T does not implement I (missing method M)

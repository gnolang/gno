package main

type I interface{ M() }

type T struct{}

func (*T) M() {}

func main() {
	var i I = &T{}
	_, ok := i.(*T)
	println(ok)
	_, ok = i.(T)
	println(ok)
}

// Error:
// main/typeassert_impossible_ptr.gno:13:10-15: impossible type assertion: main.T does not implement main.I (method M has pointer receiver)

// TypeCheckError:
// main/typeassert_impossible_ptr.gno:13:10: impossible type assertion: i.(T)
// 	T does not implement I (method M has pointer receiver)

package main

type T struct{ X int }

func check(f func()) {
	defer func() {
		println(recover().(error).Error())
	}()
	f()
}

func main() {
	var p *struct{ X int }
	check(func() { println(p.X) })
	check(func() { p.X = 1 })

	var nested *struct{ A T }
	check(func() { println(nested.A.X) })

	var embedded *struct{ T }
	check(func() { println(embedded.X) })

	pp := &p
	check(func() { println((*pp).X) })
}

// Output:
// runtime error: nil pointer dereference
// runtime error: nil pointer dereference
// runtime error: nil pointer dereference
// runtime error: nil pointer dereference
// runtime error: nil pointer dereference

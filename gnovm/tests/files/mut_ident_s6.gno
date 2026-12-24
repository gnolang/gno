package main

type T struct{ N int }

func (t *T) Name() string { return "T" }

type Namer interface{ Name() string }

type S struct {
	mut *T
}

func main() {
	var x any = &S{}
	_, ok := x.(Namer)
	println("ok:", ok)
}

// Output:
// ok: false

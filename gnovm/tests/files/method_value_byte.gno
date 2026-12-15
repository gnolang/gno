package main

type B byte

func (b B) Show() { println(b == 10) }

func main() {
	s := []B{10}
	p := &s[0]
	f := p.Show
	s[0] = 20
	f()
	defer f()

	// A converted pointer selects B's method on a plain byte.
	data := []byte{10}
	q := (*B)(&data[0])
	g := q.Show
	data[0] = 20
	g()
	defer g()
}

// Output:
// true
// true
// true
// true

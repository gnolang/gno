package main

type Counter struct{ N int }

func (c Counter) Next() int {
	c.N++
	return c.N
}

func (c Counter) Show(label string) {
	c.N++
	println(label, c.N)
}

func (c *Counter) Advance() { c.N++ }

type Sequence interface{ Next() int }

func main() {
	c := Counter{N: 10}
	f := c.Next
	println("bound", f(), f(), c.N)
	println("direct", c.Next(), c.Next(), c.N)
	var seq Sequence = c
	g := seq.Next
	println("interface", g(), g(), c.N)

	// A function field can hold the same method value across calls.
	box := struct{ next func() int }{f}
	show := c.Show
	defer show("first")
	defer show("second")

	advance := c.Advance
	c.N = 20
	advance()
	advance()
	println("pointer", c.N)
	println("snapshot", box.next(), box.next())
}

// Output:
// bound 11 11 10
// direct 11 11 10
// interface 11 11 10
// pointer 22
// snapshot 11 11
// second 11
// first 11

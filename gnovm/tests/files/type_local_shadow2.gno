package main

// As type_local_shadow, in a nested closure, for an alias, a constant and
// a local type that holds the package type.

type T struct{ a int }

type K int

func main() {
	f := func() func() int {
		return func() int {
			var x T
			type U struct{ t T }
			const c K = 3
			type T = []int
			type K string
			var u U
			var k K = "k"
			return x.a + u.t.a + int(c) + len(T{1}) + len(k)
		}
	}
	println(f()())
}

// Output:
// 5

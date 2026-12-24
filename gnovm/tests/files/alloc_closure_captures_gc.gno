// MAXALLOC: 2000000
package main

import "runtime"

// The GC recount must free dead closures' Captures and keep live ones.
// The dead closures charge ~54MB in total, well over the 2MB limit.
func main() {
	a, b, c, d := 1, 2, 3, 4
	n := 0
	for i := 0; i < 100000; i++ {
		f := func() int { return a + b + c + d }
		n += f()
	}
	var g func() int
	for i := 0; i < 10; i++ {
		old := g
		g = func() int {
			if old != nil {
				return old() + a + b + c + d
			}
			return a + b + c + d
		}
	}
	runtime.GC()
	println(n, g())
	println(runtime.MemStats())
}

// Output:
// 1000000 100
// Allocator{maxBytes:2000000, bytes:38024}

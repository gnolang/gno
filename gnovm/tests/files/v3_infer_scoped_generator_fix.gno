// PKGPATH: gno.land/r/demo/v3infm
// GNO: 0.10
package v3infm

import "filetests/extern/v3iter"

var n int

// What to write instead: the state in a struct, the write in a mut method.
type counter struct{ c int }

func (x mut *counter) next() int { x.c++; return x.c }

func newCounter() mut *counter { return &counter{} }

var _ = v3iter.Run

func main(cur realm) {
	x := newCounter()
	x.next()
	n = x.next()
	println("n:", n)
}

// Output:
// n: 2

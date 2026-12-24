// PKGPATH: gno.land/r/demo/v3umr
// GNO: 0.10
package v3umr

import "io"

// An exported method of an unexported type may take a mut receiver.
type buf struct{ n int }

func (b mut *buf) Write(p []byte) (int, error) { b.n += len(p); return len(p), nil }

var g = &buf{}

func main(cur realm) {
	var w mut io.Writer = g
	w.Write([]byte("de"))
	println(g.n)
}

// Output:
// 2

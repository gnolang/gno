// PKGPATH: gno.land/p/demo/v3mutopsel
// GNO: 0.10
package v3mutopsel

import (
	"bytes"
	"io"
)

type I interface{ mut M() int }

type S struct{ X int }

func (s mut *S) M() int { s.X++; return s.X }

type Buf []byte

func (b mut Buf) Set0(c byte) byte { b[0] = c; return b[0] }

// A leading mut on a conversion or composite literal qualifies the operand,
// not the method selected from it.
func main() {
	var b bytes.Buffer
	n, _ := mut io.Writer(&b).Write([]byte("hi"))
	println(mut I(&S{X: 10}).M(), n, b.String(), mut Buf{1, 2}.Set0(9))
}

// Output:
// 11 2 hi 9

// PKGPATH: gno.land/p/demo/v3plainmv
// GNO: 0.10
package v3plainmv

import "io"

type reader struct {
	b []byte
	i int
}

func (r mut *reader) ReadByte() (byte, error) {
	c := r.b[r.i]
	r.i++
	return c, nil
}

// A method value taken through a plain io.ByteReader runs read-only too.
func first(br io.ByteReader) byte {
	f := br.ReadByte
	c, _ := f()
	return c
}

func main() {
	println(first(&reader{b: []byte("ab")}))
}

// Error:
// method ReadByte was reached through a plain interface, so it runs read-only (call it through a mut interface in gno 0.10 code; an embedded interface field needs mut too): r<VPBlock(1,0)>.i

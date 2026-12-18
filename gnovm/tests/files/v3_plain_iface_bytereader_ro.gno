// PKGPATH: gno.land/p/demo/v3plainbr
// GNO: 0.10
package v3plainbr

import "io"

type reader struct {
	b []byte
	i int
}

func (r mut *reader) ReadByte() (byte, error) {
	if r.i >= len(r.b) {
		return 0, io.EOF
	}
	c := r.b[r.i]
	r.i++
	return c, nil
}

// A plain io.ByteReader runs ReadByte read-only, so its write to r.i is
// refused even though the reader is fresh; take it as mut io.ByteReader.
func first(br io.ByteReader) byte {
	c, _ := br.ReadByte()
	return c
}

func main() {
	println(first(&reader{b: []byte("ab")}))
}

// Error:
// method ReadByte was called through plain interface io.ByteReader, so it runs read-only (take it as mut io.ByteReader): r<VPBlock(1,0)>.i

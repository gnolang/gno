// PKGPATH: gno.land/r/demo/v3convfreshmut
// GNO: 0.10
package v3convfreshmut

// A conversion that allocates (string to slice, or nil) yields a writable
// value; one between reference types aliases its operand and keeps its mut.

type Values map[string][]string

func (v mut Values) del(key string) { delete(v, key) }

type Bytes []byte

func copyNil(s []byte) mut []byte { return append([]byte(nil), s...) }
func runes(s string) []rune                        { r := []rune(s); r[0] = 'X'; return r }
func upper(b mut Bytes)           { bs := []byte(b); bs[0] = 'Z' }
func named(s mut []byte) Bytes    { b := Bytes(s); b[1] = 'Y'; return b }

type Pt struct{ X int }

type Pt2 Pt

func viaPtr(p mut *Pt) { q := (*Pt2)(p); q.X = 9 }

func main(cur realm) {
	v := Values{"a": {"1"}, "b": {"2"}}
	v.del("a")
	src := []byte("abc")
	c := copyNil(src)
	c[0] = 'q'
	b := Bytes("abc")
	upper(b)
	n := named([]byte("abc"))
	p := &Pt{}
	viaPtr(p)
	println(len(v), string(src), string(c), string(runes("abc")), string(b), string(n), p.X)
}

// Output:
// 1 abc qbc Xbc Zbc aYc 9

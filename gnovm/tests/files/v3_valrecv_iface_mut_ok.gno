// PKGPATH: gno.land/p/demo/v3vi6
// GNO: 0.10
package v3vi6

type T struct{ F int }
type S struct{ p mut *T }

func (s S) poke() { s.p.F = 9 }

type O struct{ S }
type I interface{ poke() }

func ok(o mut *O) { var i I = o; i.poke(); var a any = *o; a.(I).poke() }

func main() { o := &O{S{p: &T{F: 1}}}; ok(o); var i I = o.S; i.poke(); println(o.p.F) }

// Output:
// 9

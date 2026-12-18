// PKGPATH: gno.land/p/zzc/lib3
// GNO: 0.10
package lib3

type Box struct{ V int }

func (b mut *Box) Set(v int) { b.V = v }

type Setter interface{ Set(int) }

func ReadOnly(b *Box) {
	var s Setter = b
	s.Set(666)
}

func main() {}


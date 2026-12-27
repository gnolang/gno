// PKGPATH: gno.land/p/zzc/lib3
// GNO: 0.10
package lib3

type Box struct{ V int }

func (b mut *Box) Set(v int) { b.V = v }

type Setter interface{ mut Set(int) }

func ReadOnly(b *Box) {
	var s Setter = b
	s.Set(666)
}

func main() {}

// Error:
// gno.land/p/zzc/lib3/v3_fg_lib3.gno:13:2-12: gno 0.10: cannot call mut method Set on read-only gno.land/p/zzc/lib3.Setter (requires mut gno.land/p/zzc/lib3.Setter)

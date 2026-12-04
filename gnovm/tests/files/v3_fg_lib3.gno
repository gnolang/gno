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

// Error:
// gno.land/p/zzc/lib3/v3_fg_lib3.gno:12:6-18: interrealm v3: cannot satisfy non-mut interface gno.land/p/zzc/lib3.Setter with *gno.land/p/zzc/lib3.Box because method Set requires a mut receiver or takes a mut/scoped parameter (use mut gno.land/p/zzc/lib3.Setter)

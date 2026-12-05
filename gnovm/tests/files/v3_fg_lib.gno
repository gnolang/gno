// PKGPATH: gno.land/p/zzc/lib
// GNO: 0.10
package lib

type Box struct{ V int }

func Launder(x any) {
	var m mut any = x
	p := m.(mut *Box)
	p.V = 777
}

func main() {}

// Error:
// gno.land/p/zzc/lib/v3_fg_lib.gno:8:6-19: interrealm v3: cannot pass or assign read-only value of type interface {} where interface {} (mut) is required

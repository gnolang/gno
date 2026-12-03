// PKGPATH: gno.land/r/zzc/keepr3caller
// GNO: 0.10
package keepr3caller

import "gno.land/r/zzc/keep_victim"

func main(cur realm) {
	cp := *keep_victim.GetSecret()
	println(cp.V)
}

// Error:
// gno.land/r/zzc/keepr3caller/v3_keep_r3_copy_refused.gno:8:8-32: interrealm v3 (R3): cannot construct, embed, or copy foreign realm "gno.land/r/zzc/keep_victim" value type gno.land/r/zzc/keep_victim.Secret outside its defining realm (use pointer *T instead)

// TypeCheckError:
// gno.land/r/zzc/keepr3caller/v3_keep_r3_copy_refused.gno:8:2: cannot hold a value of gno.land/r/zzc/keep_victim.Secret outside its realm (use a pointer); gno.land/r/zzc/keepr3caller/v3_keep_r3_copy_refused.gno:8:8: cannot hold a value of gno.land/r/zzc/keep_victim.Secret outside its realm (use a pointer)

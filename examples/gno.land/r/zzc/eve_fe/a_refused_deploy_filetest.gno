// PKGPATH: gno.land/r/zzc/eve_fe_a
package eve_fe_a

import "gno.land/r/zzc/rv_fe_bad"

func main(cur realm) {
	b := &rv_fe_bad.Box{V: 1}
	b.Set(2)
}

// Error:
// gno.land/r/zzc/rv_fe_bad/rv_fe_bad.gno:5:28-31: interrealm v3: cannot mutate read-only reference b<VPBlock(1,0)>.V (requires mut qualifier)

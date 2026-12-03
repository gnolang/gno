// PKGPATH: gno.land/r/zzc/keepb1mutrecv
// GNO: 0.10
package keepb1mutrecv

type Box struct {
	V int
}

func (b mut *Box) Set(v int) {
	b.V = v
}

func main(cur realm) {}

// Error:
// gno.land/r/zzc/keepb1mutrecv/v3_keep_b1_mut_recv_refused.gno:9:1-11:2: interrealm v3 (Law B1): exported non-crossing realm method Set cannot have mut receiver *gno.land/r/zzc/keepb1mutrecv.Box (add cur realm to make it crossing)

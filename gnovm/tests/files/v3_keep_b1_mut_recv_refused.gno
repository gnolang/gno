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
// gno.land/r/zzc/keepb1mutrecv/v3_keep_b1_mut_recv_refused.gno:9:1-11:2: gno 0.10: exported non-crossing realm method Set cannot have mut receiver mut *gno.land/r/zzc/keepb1mutrecv.Box (add cur realm to make it crossing)

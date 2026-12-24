// PKGPATH: gno.land/r/demo/keepstrangeriface
// GNO: 0.10
package keepstrangeriface

import "gno.land/r/tests/vm/ifacevictim"

type setter interface {
	mut Set(string, any) bool
}

func main(cur realm) {
	var s setter = ifacevictim.Tree()
	s.Set("k", 1)
}

// Error:
// gno.land/r/demo/keepstrangeriface/v3_keep_stranger_iface_refused.gno:13:2-15: gno 0.10: cannot call mut method Set on read-only gno.land/r/demo/keepstrangeriface.setter (requires mut gno.land/r/demo/keepstrangeriface.setter)

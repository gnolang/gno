// PKGPATH: gno.land/r/tests/vm/scratchviewlib
package scratchviewlib

import (
	"gno.land/p/demo/tests/setlib"
	"gno.land/r/tests/vm/scratchstretch"
)

// A read-only stretch writes the objects it made; library code reached
// through an untrusted interface runs view-only and writes none of the
// realm's objects, fresh or stored, inside a stretch or not.
func main(cur realm) {
	println("own:", revive(func() { scratchstretch.RunStretch(cross(cur), nil) }))
	println(scratchstretch.Get())
	println("lib in stretch:", revive(func() { scratchstretch.RunStretch(cross(cur), setlib.Direct{}) }))
	println(scratchstretch.Get())
	println("lib fresh:", revive(func() { scratchstretch.Run(cross(cur), setlib.Direct{}) }))
	println(scratchstretch.Get())
	println("lib stored:", revive(func() { scratchstretch.RunStored(cross(cur), setlib.Direct{}) }))
	println(scratchstretch.Get())
}

// Output:
// own: undefined
// 2
// lib in stretch: cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): *(p<VPBlock(1,1)>)
// 2
// lib fresh: cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): *(p<VPBlock(1,1)>)
// 2
// lib stored: cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): *(p<VPBlock(1,1)>)
// 2

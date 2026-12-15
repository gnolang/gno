// PKGPATH: gno.land/r/tests/vm/methodvaluerecv
package methodvaluerecv

import "gno.land/r/tests/vm/mvvictim"

// A method value never writes, whatever its receiver: a nil pointer, a plain
// value or an object. A function literal in a library's package variable,
// called by name, acts for the caller.
func main(cur realm) {
	println("nil pointer:", revive(func() { mvvictim.Do(cross(cur), 0) }), mvvictim.Get())
	println("plain value:", revive(func() { mvvictim.Do(cross(cur), 1) }), mvvictim.Get())
	println("object:", revive(func() { mvvictim.Do(cross(cur), 2) }), mvvictim.Get())
	println("literal:", revive(func() { mvvictim.Do(cross(cur), 3) }), mvvictim.Get())
}

// Output:
// nil pointer: cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): *(p<VPBlock(1,1)>) 1
// plain value: cannot directly modify readonly tainted object (write it in a named function of the realm that owns it, during a crossing call into that realm; a /p/ or standard-library package's object cannot be written after its init): *(p<VPBlock(1,1)>) 1
// object: cannot modify object owned by another realm from library code (call a crossing function of the owning realm): *(p<VPBlock(1,1)>) 1
// literal: undefined 888

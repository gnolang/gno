// PKGPATH: gno.land/p/demo/v3nic1
// GNO: 0.10
package v3nic1

type T struct{ F int }

// x := any(nil) declares a read-only any, like var x any.
func set(ro *T) {
	x := any(nil)
	x = ro
	var y mut any = x
	y.(mut *T).F = 99
}

func main() {
	t := &T{F: 1}
	set(t)
	println(t.F)
}

// Error:
// gno.land/p/demo/v3nic1/v3_nil_iface_conv_1.gno:11:6-19: interrealm v3: cannot pass or assign read-only value of type interface {} where interface {} (mut) is required

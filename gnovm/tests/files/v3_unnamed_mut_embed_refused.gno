// PKGPATH: gno.land/r/demo/v3unnamedembed
// GNO: 0.10
package v3unnamedembed

type Base struct{ V int }

func (b mut *Base) add(d int) { b.V += d }

type adder interface{ add(int) }

func main() {
	var x mut any = &struct{ mut *Base }{&Base{}}
	x.(mut adder).add(1)
}

// Error:
// gno.land/r/demo/v3unnamedembed/v3_unnamed_mut_embed_refused.gno:12:6-47: interrealm v3: cannot use value of type *struct{Base *gno.land/r/demo/v3unnamedembed.Base} as mut interface {}: an unnamed struct does not keep its embedded mut field in storage (give this type a package-level name)

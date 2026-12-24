// PKGPATH: gno.land/r/test/curcallnonstaticlocal
package curcallnonstaticlocal

// The paths the preprocess check leaves to the runtime check still allow a
// callee of this realm.

func Target(cur realm) {
	println("target")
}

func GetTarget() func(cur realm) {
	return Target
}

type Obj struct{}

func (Obj) Hit(cur realm) {
	println("hit")
}

func GetObj() Obj {
	return Obj{}
}

type Hitter interface {
	Hit(cur realm)
}

func GetHitter() Hitter {
	return Obj{}
}

func main(cur realm) {
	defer GetTarget()(cur)
	[]func(cur realm){Target}[0](cur)
	GetTarget()(cur)
	GetObj().Hit(cur)
	GetHitter().Hit(cur)
}

// Output:
// target
// target
// hit
// hit
// target

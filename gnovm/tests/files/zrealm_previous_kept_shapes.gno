// PKGPATH: gno.land/r/demo/prevkeptshapes
package prevkeptshapes

// A callee keeps cur.Previous() in each shape it can hand back, and
// none reads current or crosses once the caller's frame is topmost.

type holder struct{ k realm }

func (h holder) Check() bool { return h.k.IsCurrent() }

func KeepClosure(cur realm) func() bool {
	kept := cur.Previous()
	return func() bool { return kept.IsCurrent() }
}

func KeepMethod(cur realm) func() bool {
	return holder{k: cur.Previous()}.Check
}

func KeepRaw(cur realm) realm {
	return cur.Previous()
}

func Inner(cur realm) func() bool {
	kept := cur.Previous().Previous()
	return func() bool { return kept.IsCurrent() }
}

func Mid(cur realm) func() bool {
	return Inner(cross(cur))
}

func KeepSub(cur realm) func() string {
	kept := cur.Previous()
	return func() (res string) {
		defer func() {
			if r := recover(); r != nil {
				res = "refused: " + r.(string)
			}
		}()
		_ = kept.Sub("y")
		return "minted"
	}
}

func KeepOwnSubPrevious(cur realm) func() bool {
	kept := cur.Sub("y").Previous()
	return func() bool { return kept.IsCurrent() }
}

func KeepCross(cur realm) func() {
	kept := cur.Previous()
	return func() { Target(cross(kept)) }
}

func Target(cur realm) { println("target entered as:", cur.Previous().PkgPath()) }

func main(cur realm) {
	println("closure:", KeepClosure(cross(cur))())
	println("method value:", KeepMethod(cross(cur))())
	raw := KeepRaw(cross(cur))
	println("raw value:", raw.IsCurrent(), raw == cur)
	f := KeepClosure(cross(cur))
	func() {
		defer func() { println("defer:", f()) }()
	}()
	println("two hops:", Mid(cross(cur))())
	println("sub of kept:", KeepSub(cross(cur))())
	println("own sub's previous:", KeepOwnSubPrevious(cross(cur))())
	sub := cur.Sub("x")
	println("sub closure:", KeepClosure(cross(sub))())
	println("sub method value:", KeepMethod(cross(sub))())
	println("sub two hops:", Mid(cross(sub))())
	KeepCross(cross(sub))()
}

// Output:
// closure: false
// method value: false
// raw value: false false
// defer: false
// two hops: false
// sub of kept: refused: Sub: receiver is not the live cur (stale, sibling, or a sub-token)
// own sub's previous: false
// sub closure: false
// sub method value: false
// sub two hops: false

// Error:
// cross: rlm is not the current cur (stale capture or sibling frame)

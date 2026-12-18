// Package staticeval is test infrastructure for the preprocess check of a
// non-crossing call of a crossing function, `f(cur)`. That check must not run
// code, or read state that can change, to find the callee's realm: Bump has a
// side effect that a filetest expects never to happen, and the getters and
// variables hand out a crossing function, method and interface method of this
// realm, which another realm may not cur-call.
package staticeval

var bumps int

// Bump records that it ran.
func Bump() int {
	bumps++
	return 0
}

// Bumps returns how many times Bump ran.
func Bumps() int {
	return bumps
}

// Touch is a crossing function of this realm.
func Touch(cur realm) {}

// GetTouch returns Touch.
func GetTouch() func(cur realm) {
	return Touch
}

// TouchVar holds Touch, in a variable this realm could reassign.
var TouchVar = Touch

// Obj has a crossing method of this realm.
type Obj struct{}

// O is an Obj, in a variable this realm could reassign.
var O Obj

// Hit is a crossing method of this realm.
func (Obj) Hit(cur realm) {}

// GetObj returns an Obj.
func GetObj() Obj {
	return Obj{}
}

// Hitter is satisfied by Obj.
type Hitter interface {
	Hit(cur realm)
}

// GetHitter returns an Obj as a Hitter.
func GetHitter() Hitter {
	return Obj{}
}

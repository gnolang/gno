// Package v3pending holds a slot that stays unsaved while Run is suspended
// in its callback, for gnovm/tests/files/v3_mut_assert_pending_owner.gno.
package v3pending

var pending mut *int

func Pending() *int { return pending }

func Run(cur realm, f func(cur realm)) {
	pending = new(int)
	*pending = 1
	f(cross(cur))
	println("after:", *pending)
}

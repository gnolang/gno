// PKGPATH: gno.land/r/launderrh_mv_stored_bound_mv
package launderrh_mv_stored_bound_mv

// UPDATED (view-by-default): a method value acts for the realm that bound
// it. The attacker bound captured.BumpToPwn, so when the victim's hook loop
// calls it the write runs with the attacker's storage and is refused. Now the
// victim's gate copies it without a maker; the library code's write is refused.
// The analysis below was written before the explicit-entry rule.

// Stored bound-method-value laundering probe.
//
// 1. Attacker reads victim's exposed /p/-typed pointer field
//    (`&we.Immutable` aliasing victim memory).
// 2. Attacker BINDS the /p/-method-value `captured.BumpToPwn` —
//    type is `func()`, fits PlainHook.
// 3. Attacker registers the bound method value as a PlainHook in
//    /r/-victim state via RegisterPlainHook.
// 4. Attacker calls RunPlainHooks(). Inside RunPlainHooks (borrow rule #1
//    → m.Realm = /r/-victim), the loop body invokes h(). The bound
//    method value has no borrow rule #1 body source (it's a /p/-method), but
//    PushFrameCall sees the captured recv pointer is /r/-victim-
//    stamped → borrow rule #2 → m.Realm = /r/-victim during BumpToPwn → the
//    write commits under victim authority.
//
// This is a STORED variant where the dangerous function is a bound
// /p/-method value, no callback parameter is passed at the call site.
// It exercises the same borrow rule #2 receiver-borrow primitive as the
// known /p/-method-on-/r/-pointer attack, but through hook storage.

import (
	"gno.land/r/tests/vm/launderrvictim"
)

func main(cur realm) {
	launderrvictim.ClearHooks(cross(cur))
	println("before:", launderrvictim.ReadEmbed())

	we := launderrvictim.GetWithEmbed()
	captured := &we.Immutable
	launderrvictim.RegisterPlainHook(cross(cur), captured.BumpToPwn) // bound mv
	launderrvictim.RunPlainHooks(cross(cur))

	println("after: ", launderrvictim.ReadEmbed())
}

// Output:
// before: embed-orig

// Error:
// gno.land/r/tests/vm/launderrvictim's code is read-only here: a function value writes only as a literal called where it is written, or passed in place to a plain function of this realm or a /p/ function called by name, while that call runs (otherwise give it a cur realm parameter and call it with cross): i<VPBlock(1,0)>.Field

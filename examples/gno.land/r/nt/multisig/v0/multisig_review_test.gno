package multisig

import (
	"strings"
	"testing"

	msig "gno.land/p/nt/multisig/v0"
	"gno.land/p/nt/uassert/v0"
)

func TestCreateRejectsCaseVariantSigners(cur realm, t *testing.T) {
	at(t0, alice)
	upper := strings.ToUpper(alice.String())
	uassert.True(t, address(upper).IsValid())
	func(cur realm) {
		mustPanic(t, "duplicate signer", func() {
			Create(cur, "dup", alice.String()+","+upper, 2, 0)
		})
		id := Create(cur, "canon", upper, 1, 0)
		uassert.Equal(t, alice.String(), SignerAt(id, 0).String())
		uassert.Equal(t, 1, SignerCount(id))
	}(cross(cur))
}

func TestRogueCannotCancelOwnRemoval(cur realm, t *testing.T) {
	at(t0, alice)
	var id, prop int64
	func(cur realm) {
		id = Create(cur, "veto", alice.String()+","+bob.String()+","+carol.String(), 2, 0)
		prop = ProposeRemoveSigner(cur, id, carol, t0+1000, "remove carol")
		Approve(cur, id, prop)
	}(cross(cur))
	at(t0+1, carol)
	func(cur realm) {
		mustPanic(t, "only the proposer", func() { Cancel(cur, id, prop) })
		Reject(cur, id, prop)
	}(cross(cur))
	uassert.Equal(t, "pending", ProposalStatus(id, prop))
	uassert.Equal(t, 1, RejectionCount(id, prop))
	at(t0+1, bob)
	func(cur realm) {
		Approve(cur, id, prop)
		Execute(cur, id, prop)
	}(cross(cur))
	uassert.False(t, IsSigner(id, carol))
	uassert.Equal(t, "executed", ProposalStatus(id, prop))
}

func TestCreatorCannotFillSafeCap(cur realm, t *testing.T) {
	at(t0, dave)
	func(cur realm) {
		room := msig.MaxSafesPerCreator - safesByCreator(dave)
		for i := 0; i < room; i++ {
			Create(cur, "spam", dave.String(), 1, 0)
		}
		mustPanic(t, "too many safes for this creator", func() {
			Create(cur, "spam", dave.String(), 1, 0)
		})
	}(cross(cur))
	uassert.Equal(t, msig.MaxSafesPerCreator, safesByCreator(dave))
	uassert.True(t, SafeCount() < maxSafes)
	at(t0, alice)
	func(cur realm) {
		before := safesByCreator(alice)
		id := Create(cur, "still-open", alice.String(), 1, 0)
		uassert.True(t, id > 0)
		uassert.Equal(t, before+1, safesByCreator(alice))
	}(cross(cur))
}

func TestConsumePinsTrustedSafe(cur realm, t *testing.T) {
	const worker = "gno.land/r/demo/worker"
	at(t0, alice)
	var legit int64
	func(cur realm) {
		legit = Create(cur, "legit", alice.String()+","+bob.String(), 2, 0)
	}(cross(cur))
	at(t0, carol)
	var rogue, prop int64
	func(cur realm) {
		rogue = Create(cur, "rogue", carol.String(), 1, 0)
		prop = ProposeCall(cur, rogue, worker, "steal", t0+1000, "")
		Approve(cur, rogue, prop)
		Execute(cur, rogue, prop)
	}(cross(cur))

	testing.SetRealm(testing.NewCodeRealm(worker))
	func(cur realm) {
		mustPanic(t, "unauthorized", func() {
			Consume(cur, rogue, prop, SafeAddress(legit), 2)
		})
		mustPanic(t, "threshold", func() {
			Consume(cur, rogue, prop, SafeAddress(rogue), 2)
		})
		payload := Consume(cur, rogue, prop, SafeAddress(rogue), 1)
		uassert.Equal(t, "steal", payload)
	}(cross(cur))
}

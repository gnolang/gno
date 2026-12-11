package multisig

import (
	"chain"
	"strings"
	"testing"

	"gno.land/p/nt/uassert/v0"
	"gno.land/p/nt/urequire/v0"
)

func TestCanonicalSignerDuplicates(cur realm, t *testing.T) {
	upper := strings.ToUpper(alice.String())
	uassert.True(t, address(upper).IsValid(), "uppercase bech32 is accepted by IsValid")
	pkg, _ := host()
	withHost(cross(cur), pkg, func(cur realm) {
		_, err := New(0, cur, alice, "dup", alice.String()+","+upper, 2, 0)
		uassert.ErrorContains(t, err, ErrDuplicateSigner.Error())
		s, err := New(0, cur, alice, "canon", upper, 1, 0)
		urequire.NoError(t, err)
		uassert.Equal(t, alice.String(), s.SignerAt(0).String())
	})

	s := newSafe(cross(cur), 2, 0)
	as(alice, cur, func(cur realm) {
		_, err := s.ProposeAddSigner(0, cur, address(upper), t0+1000, "", t0)
		uassert.ErrorContains(t, err, ErrDuplicateSigner.Error())
		_, err = s.ProposeAddSigner(0, cur, address(strings.ToUpper(bob.String())), t0+1000, "", t0)
		uassert.ErrorContains(t, err, ErrDuplicateSigner.Error())
		id, err := s.ProposeAddSigner(0, cur, address(strings.ToUpper(dave.String())), t0+1000, "", t0)
		urequire.NoError(t, err)
		view, err := s.View(id)
		urequire.NoError(t, err)
		uassert.Equal(t, dave.String(), view.Signer.String())
		pay, err := s.ProposeCoin(0, cur, address(strings.ToUpper(dest.String())), "ugnot", 1, t0+1000, "", t0)
		urequire.NoError(t, err)
		view, err = s.View(pay)
		urequire.NoError(t, err)
		uassert.Equal(t, dest.String(), view.To.String())
	})
}

func TestRogueCannotCancelOwnRemoval(cur realm, t *testing.T) {
	s := newSafe(cross(cur), 2, 0)
	var prop int64
	as(alice, cur, func(cur realm) {
		var err error
		prop, err = s.ProposeRemoveSigner(0, cur, carol, t0+1000, "remove carol", t0)
		urequire.NoError(t, err)
		urequire.NoError(t, s.Approve(0, cur, prop, t0))
	})
	as(carol, cur, func(cur realm) {
		uassert.ErrorContains(t, s.Cancel(0, cur, prop, t0), ErrNotProposer.Error())
		urequire.NoError(t, s.Reject(0, cur, prop, t0))
	})
	view, err := s.View(prop)
	urequire.NoError(t, err)
	uassert.Equal(t, StatusPending.String(), view.Status.String())
	n, err := s.RejectionCount(prop)
	urequire.NoError(t, err)
	uassert.Equal(t, 1, n)
	as(bob, cur, func(cur realm) {
		urequire.NoError(t, s.Approve(0, cur, prop, t0))
		_, err := s.Execute(0, cur, prop, t0)
		urequire.NoError(t, err)
	})
	uassert.False(t, s.IsSigner(carol))
}

func TestRejectCancelsOnceBlocked(cur realm, t *testing.T) {
	s := newSafe(cross(cur), 2, 0)
	var prop int64
	as(alice, cur, func(cur realm) {
		var err error
		prop, err = s.ProposeCoin(0, cur, dest, "ugnot", 1, t0+1000, "", t0)
		urequire.NoError(t, err)
	})
	// 2 of 3 needs 2 rejections before the proposal can no longer pass.
	as(bob, cur, func(cur realm) {
		urequire.NoError(t, s.Reject(0, cur, prop, t0))
		uassert.ErrorContains(t, s.Reject(0, cur, prop, t0), ErrDuplicateRejection.Error())
	})
	view, err := s.View(prop)
	urequire.NoError(t, err)
	uassert.Equal(t, StatusPending.String(), view.Status.String())
	as(carol, cur, func(cur realm) {
		urequire.NoError(t, s.Reject(0, cur, prop, t0))
	})
	view, err = s.View(prop)
	urequire.NoError(t, err)
	uassert.Equal(t, StatusCancelled.String(), view.Status.String())
}

func TestConsumeRejectsAttackerSafe(cur realm, t *testing.T) {
	legit := newSafe(cross(cur), 2, 0)
	pkg, _ := host()
	var attacker *Safe
	withHost(cross(cur), pkg, func(cur realm) {
		var err error
		attacker, err = New(0, cur, dave, "rogue", dave.String(), 1, 0)
		urequire.NoError(t, err)
		_, err = attacker.Bind(2)
		urequire.NoError(t, err)
	})
	uassert.NotEqual(t, legit.Address().String(), attacker.Address().String())
	const worker = "gno.land/r/demo/worker"
	var prop int64
	as(dave, cur, func(cur realm) {
		var err error
		prop, err = attacker.ProposeCall(0, cur, worker, "steal", t0+1000, "", t0)
		urequire.NoError(t, err)
		urequire.NoError(t, attacker.Approve(0, cur, prop, t0))
		_, err = attacker.Execute(0, cur, prop, t0)
		urequire.NoError(t, err)
	})
	asCode(worker, cur, func(cur realm) {
		_, err := attacker.Consume(0, cur, prop, legit.Address(), 2, t0)
		uassert.ErrorContains(t, err, ErrUnauthorized.Error())
		_, err = attacker.Consume(0, cur, prop, attacker.Address(), 2, t0)
		uassert.ErrorContains(t, err, ErrThreshold.Error())
		payload, err := attacker.Consume(0, cur, prop, attacker.Address(), 1, t0)
		urequire.NoError(t, err)
		uassert.Equal(t, "steal", payload)
	})
}

func TestNewUsesCallerRealm(cur realm, t *testing.T) {
	factory := "gno.land/r/nt/multisig/v0"
	forged := testing.MakeRealm(chain.PackageAddress(factory), factory, testing.OriginRealm())
	_, err := New(0, forged, alice, "spoof", alice.String(), 1, 0)
	uassert.ErrorContains(t, err, ErrStaleRealm.Error())

	const evil = "gno.land/r/demo/evil"
	var s *Safe
	withHost(cross(cur), evil, func(cur realm) {
		var herr error
		s, herr = New(0, cur, alice, "evil", alice.String(), 1, 0)
		urequire.NoError(t, herr)
		_, herr = s.Bind(1)
		urequire.NoError(t, herr)
	})
	uassert.Equal(t, evil, s.HostPkg())
	uassert.NotEqual(t, chain.DerivePkgSubAddr(factory, "s/1").String(), s.Address().String())
	uassert.Equal(t, chain.DerivePkgSubAddr(evil, "s/1").String(), s.Address().String())
}

func TestRaisingDelayCanExpirePendingSpend(cur realm, t *testing.T) {
	s := newSafe(cross(cur), 1, 0)
	as(alice, cur, func(cur realm) {
		soon, err := s.ProposeCoin(0, cur, dest, "ugnot", 1, t0+100, "", t0)
		urequire.NoError(t, err)
		later, err := s.ProposeCoin(0, cur, dest, "ugnot", 1, t0+10_000, "", t0)
		urequire.NoError(t, err)
		change, err := s.ProposeDelay(0, cur, 500, t0+10_000, "", t0)
		urequire.NoError(t, err)
		urequire.NoError(t, s.Approve(0, cur, change, t0))
		_, err = s.Execute(0, cur, change, t0)
		urequire.NoError(t, err)
		urequire.NoError(t, s.Approve(0, cur, soon, t0))
		urequire.NoError(t, s.Approve(0, cur, later, t0))
		_, err = s.Execute(0, cur, soon, t0+100)
		uassert.ErrorContains(t, err, ErrExpired.Error())
		_, err = s.Execute(0, cur, later, t0+499)
		uassert.ErrorContains(t, err, ErrTimelock.Error())
		_, err = s.Execute(0, cur, later, t0+500)
		urequire.NoError(t, err)
	})
}

func TestLoweringDelayDoesNotSpeedPendingSpend(cur realm, t *testing.T) {
	s := newSafe(cross(cur), 1, 500)
	as(alice, cur, func(cur realm) {
		id, err := s.ProposeCoin(0, cur, dest, "ugnot", 1, t0+10_000, "", t0)
		urequire.NoError(t, err)
		change, err := s.ProposeDelay(0, cur, 0, t0+10_000, "", t0)
		urequire.NoError(t, err)
		urequire.NoError(t, s.Approve(0, cur, change, t0))
		// The change itself waits out the delay it is replacing.
		_, err = s.Execute(0, cur, change, t0)
		uassert.ErrorContains(t, err, ErrTimelock.Error())
		_, err = s.Execute(0, cur, change, t0+500)
		urequire.NoError(t, err)
		uassert.Equal(t, int64(0), s.Delay())
		urequire.NoError(t, s.Approve(0, cur, id, t0+500))
		_, err = s.Execute(0, cur, id, t0+999)
		uassert.ErrorContains(t, err, ErrTimelock.Error())
		_, err = s.Execute(0, cur, id, t0+1000)
		urequire.NoError(t, err)
	})
}

func TestUnconsumedCallsExpire(cur realm, t *testing.T) {
	s := newSafe(cross(cur), 1, 0)
	const worker = "gno.land/r/demo/worker"
	as(alice, cur, func(cur realm) {
		for i := 0; i < MaxRetained; i++ {
			id, err := s.ProposeCall(0, cur, worker, "p", t0+10_000, "", t0)
			urequire.NoError(t, err)
			urequire.NoError(t, s.Approve(0, cur, id, t0))
			_, err = s.Execute(0, cur, id, t0)
			urequire.NoError(t, err)
		}
		_, err := s.ProposeCoin(0, cur, dest, "ugnot", 1, t0+ConsumeWindow+1000, "", t0+ConsumeWindow-1)
		uassert.ErrorContains(t, err, ErrHistory.Error())
	})
	asCode(worker, cur, func(cur realm) {
		_, err := s.Consume(0, cur, 1, s.Address(), 1, t0+ConsumeWindow)
		uassert.ErrorContains(t, err, ErrExpired.Error())
	})
	as(alice, cur, func(cur realm) {
		id, err := s.ProposeCoin(0, cur, dest, "ugnot", 1, t0+ConsumeWindow+1000, "", t0+ConsumeWindow)
		urequire.NoError(t, err)
		_, err = s.View(1)
		uassert.ErrorContains(t, err, ErrUnknownProposal.Error())
		view, err := s.View(id)
		urequire.NoError(t, err)
		uassert.Equal(t, KindCoin.String(), view.Kind.String())
	})
}

func TestThresholdLowerArmsAtExecution(cur realm, t *testing.T) {
	s := newSafe(cross(cur), 3, 0)
	var spend, lower int64
	as(alice, cur, func(cur realm) {
		var err error
		spend, err = s.ProposeCoin(0, cur, dest, "ugnot", 1, t0+10_000, "", t0)
		urequire.NoError(t, err)
		urequire.NoError(t, s.Approve(0, cur, spend, t0))
		lower, err = s.ProposeThreshold(0, cur, 2, t0+10_000, "", t0)
		urequire.NoError(t, err)
		urequire.NoError(t, s.Approve(0, cur, lower, t0))
	})
	as(bob, cur, func(cur realm) {
		urequire.NoError(t, s.Approve(0, cur, spend, t0))
		urequire.NoError(t, s.Approve(0, cur, lower, t0))
	})
	view, err := s.View(spend)
	urequire.NoError(t, err)
	uassert.False(t, view.Armed, "two approvals do not arm a 3-of-3 proposal")
	as(carol, cur, func(cur realm) {
		urequire.NoError(t, s.Approve(0, cur, lower, t0+5))
		_, err := s.Execute(0, cur, lower, t0+5)
		urequire.NoError(t, err)
	})
	view, err = s.View(spend)
	urequire.NoError(t, err)
	uassert.True(t, view.Armed)
	uassert.Equal(t, t0+5, view.ArmedAt, "arming starts when the threshold drops, not when the second vote landed")
	as(alice, cur, func(cur realm) {
		_, err := s.Execute(0, cur, spend, t0+5)
		urequire.NoError(t, err)
	})
}

func TestConflictingGovernanceBothArmed(cur realm, t *testing.T) {
	dropFirst := newSafe(cross(cur), 2, 0)
	var drop, high int64
	as(alice, cur, func(cur realm) {
		var err error
		drop, err = dropFirst.ProposeRemoveSigner(0, cur, carol, t0+1000, "", t0)
		urequire.NoError(t, err)
		high, err = dropFirst.ProposeThreshold(0, cur, 3, t0+1000, "", t0)
		urequire.NoError(t, err)
		urequire.NoError(t, dropFirst.Approve(0, cur, drop, t0))
		urequire.NoError(t, dropFirst.Approve(0, cur, high, t0))
	})
	as(bob, cur, func(cur realm) {
		urequire.NoError(t, dropFirst.Approve(0, cur, drop, t0))
		urequire.NoError(t, dropFirst.Approve(0, cur, high, t0))
		_, err := dropFirst.Execute(0, cur, drop, t0)
		urequire.NoError(t, err)
		_, err = dropFirst.Execute(0, cur, high, t0)
		uassert.ErrorContains(t, err, ErrThreshold.Error())
	})

	highFirst := newSafe(cross(cur), 2, 0)
	as(alice, cur, func(cur realm) {
		var err error
		high, err = highFirst.ProposeThreshold(0, cur, 3, t0+1000, "", t0)
		urequire.NoError(t, err)
		drop, err = highFirst.ProposeRemoveSigner(0, cur, carol, t0+1000, "", t0)
		urequire.NoError(t, err)
		urequire.NoError(t, highFirst.Approve(0, cur, high, t0))
		urequire.NoError(t, highFirst.Approve(0, cur, drop, t0))
	})
	as(bob, cur, func(cur realm) {
		urequire.NoError(t, highFirst.Approve(0, cur, high, t0))
		urequire.NoError(t, highFirst.Approve(0, cur, drop, t0))
		_, err := highFirst.Execute(0, cur, high, t0)
		urequire.NoError(t, err)
		_, err = highFirst.Execute(0, cur, drop, t0)
		uassert.ErrorContains(t, err, ErrNotReady.Error(), "raising the threshold disarms the removal")
	})
	as(carol, cur, func(cur realm) {
		urequire.NoError(t, highFirst.Approve(0, cur, drop, t0))
		_, err := highFirst.Execute(0, cur, drop, t0)
		uassert.ErrorContains(t, err, ErrLastSigner.Error())
	})
}

// TestGasAtCaps builds a 32-signer safe at both list caps and executes
// a signer removal, which re-arms every other proposal. `gno test -v
// -run TestGasAtCaps` prints this test's GAS line. 2026-12-11: 324727434,
// including the setup that fills the caps.
func TestGasAtCaps(cur realm, t *testing.T) {
	s := newConfigured(cross(cur), 2, 0, signerCSV(MaxSigners))
	finished := MaxRetained - MaxPending
	for batch := 0; batch < finished/MaxPendingPerSigner; batch++ {
		start := int64(batch*MaxPendingPerSigner + 1)
		as(signerN(0), cur, func(cur realm) {
			for i := 0; i < MaxPendingPerSigner; i++ {
				id, err := s.ProposeCoin(0, cur, dest, "ugnot", 1, t0+10_000, "", t0)
				urequire.NoError(t, err)
				urequire.NoError(t, s.Approve(0, cur, id, t0))
			}
		})
		as(signerN(1), cur, func(cur realm) {
			for id := start; id < start+int64(MaxPendingPerSigner); id++ {
				urequire.NoError(t, s.Approve(0, cur, id, t0))
				_, err := s.Execute(0, cur, id, t0)
				urequire.NoError(t, err)
			}
		})
	}

	as(signerN(0), cur, func(cur realm) {
		id, err := s.ProposeRemoveSigner(0, cur, signerN(MaxSigners-1), t0+10_000, "", t0)
		urequire.NoError(t, err)
		urequire.NoError(t, s.Approve(0, cur, id, t0))
		for i := 0; i < MaxPendingPerSigner-1; i++ {
			coin, err := s.ProposeCoin(0, cur, dest, "ugnot", 1, t0+10_000, "", t0)
			urequire.NoError(t, err)
			urequire.NoError(t, s.Approve(0, cur, coin, t0))
		}
	})
	for i := 1; i < MaxPending/MaxPendingPerSigner; i++ {
		who := signerN(i)
		as(who, cur, func(cur realm) {
			for j := 0; j < MaxPendingPerSigner; j++ {
				coin, err := s.ProposeCoin(0, cur, dest, "ugnot", 1, t0+10_000, "", t0)
				urequire.NoError(t, err)
				urequire.NoError(t, s.Approve(0, cur, coin, t0))
			}
		})
	}
	uassert.Equal(t, MaxRetained, s.ProposalCount())
	uassert.Equal(t, MaxPending, s.PendingCount())

	var remove int64
	for _, view := range s.Recent(MaxPending) {
		if view.Kind == KindRemoveSigner {
			remove = view.ID
		}
	}
	if remove == 0 {
		t.Fatal("missing removal")
	}
	as(signerN(1), cur, func(cur realm) {
		urequire.NoError(t, s.Approve(0, cur, remove, t0))
		_, err := s.Execute(0, cur, remove, t0)
		urequire.NoError(t, err)
	})
	uassert.False(t, s.IsSigner(signerN(MaxSigners-1)))
	uassert.Equal(t, MaxRetained, s.ProposalCount())
	t.Logf("executed signer removal at %d signers, %d pending, %d retained", MaxSigners, MaxPending, MaxRetained)
}

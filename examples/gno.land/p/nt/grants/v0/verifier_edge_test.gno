package grants

import (
	"testing"
	"time"

	"gno.land/p/nt/uassert/v0"
	"gno.land/p/nt/urequire/v0"
)

const sec = time.Second

// plainTwo is a two-tranche grant with no advance under the test rules.
func plainTwo() []Tranche { return []Tranche{{"a", 100}, {"b", 100}} }

// verified returns a program holding one grant approved with a verifier.
func verified(t *testing.T, ts []Tranche) (*Program, int) {
	p := program(t)
	id := apply(t, p, golf, ts, t0)
	urequire.NoError(t, p.Approve(id, 1000, "", "", verifier, t0))
	return p, id
}

// Deadline for tranche 0: approval + period (30d) + expiry (60d) = day 90.
func TestEdgeSignOffAtDeadline(t *testing.T) {
	p, id := verified(t, plainTwo())
	deadline := at(90 * day)
	urequire.NoError(t, p.Report(golf, id, "a", "", deadline.Add(-2*sec)))
	urequire.NoError(t, verify(p, verifier, id, 0, deadline.Add(-sec)))
	g, _ := p.Get(id)
	uassert.True(t, p.ExpiresAt(g).IsZero())
	uassert.ErrorIs(t, p.Expire(id, deadline), ErrNotExpired)

	signed := deadline.Add(-sec)
	_, _, err := p.Claim(id, signed.Add(14*day-sec))
	uassert.ErrorIs(t, err, ErrNotDue)
	claim(t, p, id, signed.Add(14*day))

	// Tranche 1: payment + period + expiry.
	d2 := signed.Add(14 * day).Add(90 * day)
	urequire.NoError(t, p.Report(golf, id, "b", "", d2.Add(-sec)))
	uassert.ErrorIs(t, verify(p, verifier, id, 1, d2), ErrExpired)
	uassert.ErrorIs(t, p.Report(golf, id, "b2", "", d2), ErrExpired)
	uassert.ErrorIs(t, p.Expire(id, d2.Add(-sec)), ErrNotExpired)
	urequire.NoError(t, p.Expire(id, d2))
	uassert.Equal(t, int64(0), p.Committed())
	g, _ = p.Get(id)
	uassert.True(t, g.SignedOff(0))
	uassert.False(t, g.SignedOff(1))
	uassert.False(t, g.Unsigned())
}

func TestEdgeSignOffExactlyAtDeadline(t *testing.T) {
	p, id := verified(t, plainTwo())
	deadline := at(90 * day)
	urequire.NoError(t, p.Report(golf, id, "a", "", at(10*day)))
	uassert.ErrorIs(t, verify(p, verifier, id, 0, deadline), ErrExpired)
	uassert.ErrorIs(t, p.Report(golf, id, "a2", "", deadline), ErrExpired)
	urequire.NoError(t, p.Expire(id, deadline))
	g, _ := p.Get(id)
	uassert.False(t, g.SignedOff(0))
}

// Window counts from the sign-off, spacing from the previous payment,
// whichever is later.
func TestEdgeClaimAtWindowMinusOne(t *testing.T) {
	p, id := verified(t, []Tranche{{"a", 100}, {"b", 100}, {"c", 100}})
	urequire.NoError(t, p.Report(golf, id, "a", "", at(day)))
	_, _, err := p.Claim(id, at(80*day))
	uassert.ErrorIs(t, err, ErrUnsigned)
	urequire.NoError(t, verify(p, verifier, id, 0, at(3*day)))
	_, _, err = p.Claim(id, at(17*day-sec))
	uassert.ErrorIs(t, err, ErrNotDue)
	claim(t, p, id, at(17*day))

	// Sign-off early: spacing (day 47) dominates.
	urequire.NoError(t, p.Report(golf, id, "b", "", at(18*day)))
	urequire.NoError(t, verify(p, verifier, id, 1, at(18*day)))
	_, _, err = p.Claim(id, at(47*day-sec))
	uassert.ErrorIs(t, err, ErrNotDue)
	claim(t, p, id, at(47*day))

	// Sign-off late: window (sign-off + 14d) dominates.
	urequire.NoError(t, p.Report(golf, id, "c", "", at(48*day)))
	urequire.NoError(t, verify(p, verifier, id, 2, at(70*day)))
	_, _, err = p.Claim(id, at(84*day-sec))
	uassert.ErrorIs(t, err, ErrNotDue)
	claim(t, p, id, at(84*day))
	uassert.Equal(t, "completed", status(p, id))
}

// A report in the same second as the claim lands on the next tranche and
// needs a sign-off of its own.
func TestEdgeReportRightAfterClaim(t *testing.T) {
	p, id := verified(t, []Tranche{{"a", 100}, {"b", 100}, {"c", 100}})
	urequire.NoError(t, p.Report(golf, id, "a", "", at(day)))
	urequire.NoError(t, verify(p, verifier, id, 0, at(day)))
	claim(t, p, id, at(15*day))
	urequire.NoError(t, p.Report(golf, id, "b", "", at(15*day)))
	g, _ := p.Get(id)
	uassert.True(t, g.Unsigned())
	uassert.True(t, g.SignedOff(0))
	uassert.False(t, g.SignedOff(1))
	uassert.ErrorIs(t, verify(p, verifier, id, 0, at(15*day)), ErrStaleReport)
	_, _, err := p.Claim(id, at(80*day))
	uassert.ErrorIs(t, err, ErrUnsigned)
	urequire.NoError(t, verify(p, verifier, id, 1, at(15*day)))
	_, _, err = p.Claim(id, at(45*day-sec))
	uassert.ErrorIs(t, err, ErrNotDue)
	claim(t, p, id, at(45*day))

	// Without a verifier, the same-second report opens the window itself.
	q, plain := approved(t)
	claim(t, q, plain, at(14*day))
	urequire.NoError(t, q.Report(golf, plain, "r", "", at(14*day)))
	_, _, err = q.Claim(plain, at(44*day-sec))
	uassert.ErrorIs(t, err, ErrNotDue)
	claim(t, q, plain, at(44*day))
}

func TestEdgeCorrectionsThenSignOff(t *testing.T) {
	p, id := verified(t, plainTwo())
	urequire.NoError(t, p.Report(golf, id, "r0", "", at(day)))
	urequire.NoError(t, p.Report(golf, id, "r1", "", at(2*day)))
	urequire.NoError(t, p.Report(golf, id, "r2", "", at(3*day)))
	uassert.ErrorIs(t, p.Report(golf, id, "r3", "", at(4*day)), ErrReportsFull)
	for _, i := range []int{-1, 0, 1, 3} {
		uassert.ErrorIs(t, verify(p, verifier, id, i, at(4*day)), ErrStaleReport)
	}
	uassert.ErrorIs(t, verify(p, "V", id, 2, at(4*day)), ErrNotVerifier)
	uassert.ErrorIs(t, verify(p, "", id, 2, at(4*day)), ErrNotVerifier)
	urequire.NoError(t, verify(p, verifier, id, 2, at(4*day)))
	uassert.ErrorIs(t, verify(p, verifier, id, 2, at(4*day)), ErrVerified)
	uassert.ErrorIs(t, p.Report(golf, id, "r4", "", at(5*day)), ErrVerified)
	g, _ := p.Get(id)
	uassert.False(t, g.SignedOff(0))
	uassert.False(t, g.SignedOff(1))
	uassert.True(t, g.SignedOff(2))
	uassert.False(t, g.Unsigned())
	_, _, err := p.Claim(id, at(18*day-sec))
	uassert.ErrorIs(t, err, ErrNotDue)
	claim(t, p, id, at(18*day))
	g, _ = p.Get(id)
	uassert.True(t, g.SignedOff(2))
	uassert.False(t, g.SignedOff(1))
}

func TestEdgeSignOffThenCancel(t *testing.T) {
	p, id := verified(t, plainTwo())
	urequire.NoError(t, p.Report(golf, id, "a", "", at(day)))
	urequire.NoError(t, verify(p, verifier, id, 0, at(2*day)))
	urequire.NoError(t, p.Cancel(id, "stop", at(3*day)))
	g, _ := p.Get(id)
	uassert.True(t, g.SignedOff(0))
	uassert.False(t, g.Unsigned())
	uassert.Equal(t, int64(0), p.Committed())
	uassert.ErrorIs(t, verify(p, verifier, id, 0, at(4*day)), ErrNotActive)
	uassert.ErrorIs(t, p.Report(golf, id, "b", "", at(4*day)), ErrNotActive)
	_, _, err := p.Claim(id, at(30*day))
	uassert.ErrorIs(t, err, ErrNotActive)

	// Unsigned at cancellation stays unsigned.
	q, other := verified(t, plainTwo())
	urequire.NoError(t, q.Report(golf, other, "a", "", at(day)))
	urequire.NoError(t, q.Withdraw(golf, other, at(2*day)))
	g, _ = q.Get(other)
	uassert.False(t, g.SignedOff(0))
	uassert.False(t, g.Unsigned())
}

func TestEdgeCloseWithCancel(t *testing.T) {
	p := program(t)
	a := apply(t, p, golf, plainTwo(), t0)
	b := apply(t, p, other, plainTwo(), t0)
	c := apply(t, p, golf+"#dao", plainTwo(), t0)
	d := apply(t, p, "gno.land/r/test/pending", plainTwo(), t0)
	urequire.NoError(t, p.Approve(a, 1000, "", "", verifier, t0))
	urequire.NoError(t, p.Approve(b, 1000, "", "", verifier, t0))
	urequire.NoError(t, p.Approve(c, 1000, "", "", "", t0))
	urequire.NoError(t, p.Report(golf, a, "a", "", at(day)))
	urequire.NoError(t, verify(p, verifier, a, 0, at(day)))
	urequire.NoError(t, p.Report(other, b, "b", "", at(day)))
	urequire.NoError(t, p.Report(golf+"#dao", c, "c", "", at(day)))

	// Closed without cancelling, running grants go on: b can still be signed off.
	urequire.NoError(t, p.Close("end", false, at(2*day)))
	uassert.ErrorIs(t, p.Close("end", false, at(2*day)), ErrClosed)
	urequire.NoError(t, verify(p, verifier, b, 0, at(2*day)))
	uassert.Equal(t, int64(600), p.Committed())

	urequire.NoError(t, p.Close("end", true, at(3*day)))
	uassert.Equal(t, int64(0), p.Committed())
	uassert.ErrorIs(t, p.Close("end", true, at(3*day)), ErrClosed)
	for _, id := range []int{a, b, c} {
		g, _ := p.Get(id)
		uassert.Equal(t, "cancelled", g.Status.String())
		uassert.Equal(t, "end", g.Reason)
		uassert.False(t, g.Unsigned())
	}
	ga, _ := p.Get(a)
	gb, _ := p.Get(b)
	gc, _ := p.Get(c)
	uassert.True(t, ga.SignedOff(0))
	uassert.True(t, gb.SignedOff(0))
	uassert.False(t, gc.SignedOff(0))
	uassert.ErrorIs(t, verify(p, verifier, b, 0, at(4*day)), ErrNotActive)
	uassert.Equal(t, "pending", status(p, d))
	urequire.NoError(t, p.Expire(d, at(60*day)))
}

// A hold before the sign-off: HoldFor after the later of the hold and the
// due time the sign-off sets.
func TestEdgeHoldAroundSignOff(t *testing.T) {
	p, id := verified(t, []Tranche{{"a", 100}, {"b", 100}, {"c", 100}})
	urequire.NoError(t, p.Report(golf, id, "a", "", at(day)))
	urequire.NoError(t, p.Hold(id, 1, at(2*day)))
	urequire.NoError(t, verify(p, verifier, id, 0, at(5*day)))
	_, _, err := p.Claim(id, at(33*day-sec))
	uassert.ErrorIs(t, err, ErrNotDue)
	claim(t, p, id, at(33*day))

	// A hold after the due time pushes from the hold itself.
	urequire.NoError(t, p.Report(golf, id, "b", "", at(34*day)))
	urequire.NoError(t, verify(p, verifier, id, 1, at(34*day)))
	urequire.NoError(t, p.Hold(id, 2, at(70*day)))
	_, _, err = p.Claim(id, at(84*day-sec))
	uassert.ErrorIs(t, err, ErrNotDue)
	claim(t, p, id, at(84*day))
}

// The advance needs neither report nor sign-off; the next tranche needs both.
func TestEdgeAdvanceWithVerifier(t *testing.T) {
	p, id := verified(t, two())
	uassert.ErrorIs(t, p.Report(golf, id, "x", "", at(day)), ErrAdvance)
	uassert.ErrorIs(t, verify(p, verifier, id, 0, at(day)), ErrStaleReport)
	g, _ := p.Get(id)
	uassert.True(t, p.ExpiresAt(g).IsZero())
	_, _, err := p.Claim(id, at(14*day-sec))
	uassert.ErrorIs(t, err, ErrNotDue)
	claim(t, p, id, at(14*day))
	g, _ = p.Get(id)
	uassert.Equal(t, at(14*day+90*day).Unix(), p.ExpiresAt(g).Unix())
	urequire.NoError(t, p.Report(golf, id, "b", "", at(15*day)))
	_, _, err = p.Claim(id, at(100*day))
	uassert.ErrorIs(t, err, ErrUnsigned)
	urequire.NoError(t, verify(p, verifier, id, 0, at(15*day)))
	claim(t, p, id, at(44*day))
	g, _ = p.Get(id)
	uassert.True(t, g.SignedOff(0))
	uassert.ErrorIs(t, verify(p, verifier, id, 0, at(45*day)), ErrNotActive)
}

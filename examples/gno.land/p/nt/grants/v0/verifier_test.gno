package grants

import (
	"strings"
	"testing"
	"time"

	"gno.land/p/nt/uassert/v0"
	"gno.land/p/nt/urequire/v0"
)

const verifier = "g1committee"

func verify(p *Program, by string, id, report int, now time.Time) error {
	_, err := p.Verify(by, id, report, now)
	return err
}

// With a verifier, a report opens nothing: the verifier's sign-off of the
// latest report on the next payment does, once, and the report is then
// final. The advance needs neither.
func TestVerifierGatesEachPayment(t *testing.T) {
	p := program(t)
	id := apply(t, p, golf, two(), t0)
	urequire.NoError(t, p.Approve(id, 400, "", "", verifier, t0))
	uassert.Equal(t, int64(100), claim(t, p, id, at(14*day)))

	urequire.NoError(t, p.Report(golf, id, "v3 live", "", at(20*day)))
	_, _, err := p.Claim(id, at(9*month))
	uassert.ErrorIs(t, err, ErrUnsigned)

	uassert.ErrorIs(t, verify(p, "g1other", id, 0, at(21*day)), ErrNotVerifier)
	urequire.NoError(t, p.Report(golf, id, "v3 live, with numbers", "", at(21*day)))
	uassert.ErrorIs(t, verify(p, verifier, id, 0, at(25*day)), ErrStaleReport)
	uassert.ErrorIs(t, verify(p, verifier, id, -1, at(25*day)), ErrStaleReport)
	grantee, err := p.Verify(verifier, id, 1, at(25*day))
	urequire.NoError(t, err)
	uassert.Equal(t, golf, grantee)
	uassert.ErrorIs(t, verify(p, verifier, id, 1, at(26*day)), ErrVerified)
	uassert.ErrorIs(t, p.Report(golf, id, "one more thing", "", at(26*day)), ErrVerified)

	// Window from the sign-off (day 39), spacing from payment 1 (day 44).
	_, _, err = p.Claim(id, at(44*day-1))
	uassert.ErrorIs(t, err, ErrNotDue)
	uassert.Equal(t, int64(300), claim(t, p, id, at(44*day)))
	g, _ := p.Get(id)
	uassert.True(t, g.SignedOff(1))
	uassert.False(t, g.SignedOff(0))
	uassert.Equal(t, "completed", g.Status.String())
}

// A verifier that never signs leaves the grant to expire like an
// unreported one, and a late sign-off cannot take that expiry back.
func TestUnsignedReportExpires(t *testing.T) {
	p := program(t)
	id := apply(t, p, golf, []Tranche{{"a", 100}, {"b", 100}}, t0)
	urequire.NoError(t, p.Approve(id, 200, "", "", verifier, t0))
	urequire.NoError(t, p.Report(golf, id, "a done", "", at(10*day)))

	// Period (30 days) plus expiry (60 days) after approval.
	uassert.ErrorIs(t, p.Expire(id, at(90*day-1)), ErrNotExpired)
	g, _ := p.Get(id)
	uassert.True(t, g.Unsigned())
	uassert.False(t, g.SignedOff(0))
	uassert.ErrorIs(t, verify(p, verifier, id, 0, at(90*day)), ErrExpired)
	urequire.NoError(t, p.Expire(id, at(90*day)))
	uassert.Equal(t, int64(0), p.Committed())
}

func TestVerifyGuards(t *testing.T) {
	p, plain := approved(t)
	claim(t, p, plain, at(14*day))
	urequire.NoError(t, p.Report(golf, plain, "r", "", at(20*day)))
	uassert.ErrorIs(t, verify(p, "", plain, 0, at(20*day)), ErrNotVerifier)
	uassert.ErrorIs(t, verify(p, verifier, 99, 0, at(20*day)), ErrNotFound)

	id := apply(t, p, other, two(), t0)
	uassert.ErrorContains(t, p.Approve(id, 1000, "", "", strings.Repeat("g", MaxLink+1), t0), "verifier")
	urequire.NoError(t, p.Approve(id, 1000, "", "", verifier, t0))
	// The advance has no report to sign off.
	uassert.ErrorIs(t, verify(p, verifier, id, 0, at(day)), ErrStaleReport)
	urequire.NoError(t, p.Cancel(id, "stop", at(day)))
	uassert.ErrorIs(t, verify(p, verifier, id, 0, at(day)), ErrNotActive)
}

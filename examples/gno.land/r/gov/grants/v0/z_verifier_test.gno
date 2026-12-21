package grants

import (
	"chain"
	"strings"
	"testing"
	"time"

	"gno.land/p/nt/testutils/v0"
	"gno.land/p/nt/uassert/v0"
	"gno.land/p/nt/urequire/v0"

	gp "gno.land/p/nt/grants/v0"

	"gno.land/r/gov/dao"
)

var committee = testutils.TestAddress("committee")

// A verifier cannot be the pool, the grantee or its host. Voters see who it
// is, and the grant keeps it.
func TestApprovalNamesAVerifier(cur realm, t *testing.T) {
	const host = "gno.land/r/test/verifiedhost"
	seatMember(cur)
	id, err := desk.Apply(host+"#team", "t", "p", tranches(), 30*day, time.Now())
	urequire.NoError(t, err)
	testing.IssueCoins(Address(), coins(Committed()+400))

	testing.SetRealm(testing.NewUserRealm(member))
	uassert.AbortsContains(t, cur, "verifier", func() { NewApproveRequest(cross(cur), id, "Reviewed.", "g1nope") })
	testing.SetRealm(testing.NewUserRealm(member))
	uassert.AbortsContains(t, cur, "verifier", func() { NewApproveRequest(cross(cur), id, "Reviewed.", Address()) })
	testing.SetRealm(testing.NewUserRealm(member))
	uassert.AbortsContains(t, cur, "verifier", func() {
		NewApproveRequest(cross(cur), id, "Reviewed.", chain.PackageAddress(host+"#team"))
	})
	testing.SetRealm(testing.NewUserRealm(member))
	uassert.AbortsContains(t, cur, "verifier", func() { NewApproveRequest(cross(cur), id, "Reviewed.", chain.PackageAddress(host)) })

	// Bech32's all-uppercase spelling is stored as the address Verify will see.
	testing.SetRealm(testing.NewUserRealm(member))
	pid := dao.MustCreateProposal(cross(cur), NewApproveRequest(cross(cur), id, "Reviewed.", address(strings.ToUpper(committee.String()))))
	p, err := dao.GetProposal(pid)
	urequire.NoError(t, err)
	uassert.True(t, strings.Contains(p.Description(), "Verifier: `"+committee.String()+"`"), p.Description())
	uassert.True(t, strings.Contains(p.Description(), "signed-off report"))
	dao.MustVoteOnProposalSimple(cross(cur), int64(pid), "YES")
	urequire.True(t, dao.ExecuteProposal(cross(cur), pid))
	uassert.Equal(t, committee.String(), mustGet(id).Verifier)
}

// Only the verifier signs off, a user or a realm, and its sign-off, not the
// report, opens the review window. The pages say what the payment waits for.
func TestOnlyTheVerifierSignsOff(cur realm, t *testing.T) {
	const grantee = "gno.land/r/test/verified"
	id, err := desk.Apply(grantee, "Checked", "p", []Tranche{{"a", 100}, {"b", 100}}, 30*day, time.Now())
	urequire.NoError(t, err)
	urequire.NoError(t, desk.Approve(id, 1<<50, "", "", committee.String(), time.Now()))
	testing.IssueCoins(Address(), coins(Committed()))

	testing.SetRealm(testing.NewCodeRealm(grantee))
	Report(cross(cur), id, "a done", "")
	_, err = desk.PayableAt(id)
	uassert.ErrorIs(t, err, gp.ErrUnsigned)
	page := Render("grant/" + itoa(id))
	uassert.True(t, strings.Contains(page, "exec=\"Verify\""), page)
	uassert.True(t, strings.Contains(nextStep(mustGet(id)), "verifier's sign-off"))
	uassert.True(t, strings.Contains(Render(""), "to sign it off"))

	testing.SetRealm(testing.NewUserRealm(outsider))
	uassert.AbortsContains(t, cur, "only the grant's verifier", func() { Verify(cross(cur), id, 0) })
	testing.SetRealm(testing.NewUserRealm(committee))
	uassert.NotAborts(t, cur, func() { Verify(cross(cur), id, 0) })
	at, err := desk.PayableAt(id)
	urequire.NoError(t, err)
	uassert.Equal(t, time.Now().Add(desk.Rules().Window).Unix(), at.Unix())

	testing.SetRealm(testing.NewCodeRealm(grantee))
	uassert.AbortsContains(t, cur, "already signed off", func() { Report(cross(cur), id, "changed", "") })
	page = Render("grant/" + itoa(id))
	uassert.False(t, strings.Contains(page, "exec=\"Verify\""))
	uassert.True(t, strings.Contains(page, "signed off by the verifier"))

	// A committee realm signs off with a crossing call from its own code.
	const board = "gno.land/r/test/board"
	two, err := desk.Apply(grantee+"/two", "Checked by a realm", "p", []Tranche{{"a", 100}, {"b", 100}}, 30*day, time.Now())
	urequire.NoError(t, err)
	urequire.NoError(t, desk.Approve(two, 1<<50, "", "", chain.PackageAddress(board).String(), time.Now()))
	testing.IssueCoins(Address(), coins(Committed()))
	testing.SetRealm(testing.NewCodeRealm(grantee + "/two"))
	Report(cross(cur), two, "a done", "")
	testing.SetRealm(testing.NewCodeRealm(board))
	uassert.NotAborts(t, cur, func() { Verify(cross(cur), two, 0) })
}

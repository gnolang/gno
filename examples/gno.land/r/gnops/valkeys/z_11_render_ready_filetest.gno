// PKGPATH: gno.land/r/zzready
//
// The Render readiness count against a non-empty validator set: three
// active validators (two valopers and one genesis-style key with no valoper
// profile). The count moves as validators announce, withdraw and activate.
// It counts only pending announcements whose old signing key is still in the
// effective valset, so an activated rotation stops counting.
package zzready

import (
	"chain"
	"strings"
	"testing"

	"gno.land/p/nt/testutils/v0"
	"gno.land/r/gnops/valkeys"
	"gno.land/r/gnops/valopers"
)

const (
	alphaPub  = "gpub1pggj7ard9eg82cjtv4u52epjx56nzwgjyg9zqwpdwpd0f9fvqla089ndw5g9hcsufad77fml2vlu73fk8q8sh8v72cza5p"
	alphaNext = "gpub1pggj7ard9eg82cjtv4u52epjx56nzwgjyg9zpfswf76z89er8flnx374g7jv83fpmmlmcz6s7u5qzxgwwky6689rsdvv9w"
	alphaProf = "ec48fe3581d1d28676a7426a89c8b25968ee2da9f2b0de9ee26b35111ab482c3c3dfcbd07bd8bec291f25e1550a57644ac1921089b204b25f5ea471ef5911c0c"
	betaPub   = "gpub1pggj7ard9eg82cjtv4u52epjx56nzwgjyg9zpkuhwk6tgrnf0urd2nw6apg2nday24w2d6l9p67nf5p2zajn40a5pgzev3"
	betaNext  = "gpub1pggj7ard9eg82cjtv4u52epjx56nzwgjyg9zqgmhfpt5y284zmtytygstwr2kyjee25zx4cz0he7pgmzj2pw2ahfkr3svf"
	betaProof = "a88632db78dd9279b3b9aa36373c80be1c03f286029493c4c0e90906b36839bcac068bf2f786396f4c40caf5673d7ec5ea6d516877f20589a3da9e33c40c1b01"
	gammaPub  = "gpub1pggj7ard9eg82cjtv4u52epjx56nzwgjyg9zply2dzdgva5nq4qetyhqslrpj60f69h32gz4pmve468cegw9wrgf4kzjgj"
)

var (
	alpha = testutils.TestAddress("alpha")
	beta  = testutils.TestAddress("beta")
)

func ready() string {
	for _, l := range strings.Split(valkeys.Render(""), "\n") {
		if strings.HasPrefix(l, "**Ready:**") {
			return l
		}
	}
	return "no ready line"
}

func main(cur realm) {
	// Register before seeding the valset: Register refuses a signing key
	// that already belongs to an active validator.
	testing.SetOriginCaller(alpha)
	testing.SetRealm(testing.NewUserRealm(alpha))
	valopers.Register(cross(cur), "Alpha", "a valid description for the alpha profile", "cloud", alpha, alphaPub)
	testing.SetOriginCaller(beta)
	testing.SetRealm(testing.NewUserRealm(beta))
	valopers.Register(cross(cur), "Beta", "a valid description for the beta profile", "cloud", beta, betaPub)

	testing.SetSysParamStrings("node", "valset", "current",
		[]string{alphaPub + ":1", betaPub + ":1", gammaPub + ":1"})
	println("seeded:", ready())

	testing.SetOriginCaller(alpha)
	testing.SetRealm(testing.NewUserRealm(alpha))
	valkeys.Announce(cross(cur), alpha, alphaNext, alphaProf)
	println("alpha announced:", ready())

	testing.SetOriginCaller(beta)
	testing.SetRealm(testing.NewUserRealm(beta))
	valkeys.Announce(cross(cur), beta, betaNext, betaProof)
	println("beta announced:", ready())

	testing.SetOriginCaller(alpha)
	testing.SetRealm(testing.NewUserRealm(alpha))
	valkeys.Withdraw(cross(cur), alpha)
	println("alpha withdrawn:", ready())

	// A withdrawn announcement can be replaced, and the replacement counts.
	valkeys.Announce(cross(cur), alpha, alphaNext, alphaProf)
	println("alpha re-announced:", ready())

	// Activation rotates alpha in the valset: its old key is gone, so only
	// beta is still pending against the three active validators.
	valopers.AddToAuthList(cross(cur), alpha, chain.PackageAddress("gno.land/r/gnops/valkeys"))
	testing.SkipHeights(601)
	testing.SetOriginCaller(alpha)
	testing.SetRealm(testing.NewUserRealm(alpha))
	valkeys.Activate(cross(cur), alpha, alphaNext)
	a, _ := valkeys.GetAnnouncement(alpha)
	println("alpha activated:", string(a.Status), ready())
}

// Output:
// seeded: **Ready:** 0 of 3 active validators have a pending announcement.
// alpha announced: **Ready:** 1 of 3 active validators have a pending announcement.
// beta announced: **Ready:** 2 of 3 active validators have a pending announcement.
// alpha withdrawn: **Ready:** 1 of 3 active validators have a pending announcement.
// alpha re-announced: **Ready:** 2 of 3 active validators have a pending announcement.
// alpha activated: activated **Ready:** 1 of 3 active validators have a pending announcement.

// PKGPATH: gno.land/r/zzsigningkey
//
// The current signing address may announce but not activate, even with
// valkeys on the auth list: a stolen hot node key must not be enough to
// rotate the validator. Activating a key other than the announced one is
// refused too, see z_10.
package zzsigningkey

import (
	"chain"
	"testing"

	"gno.land/p/nt/testutils/v0"
	"gno.land/r/gnops/valkeys"
	"gno.land/r/gnops/valopers"
)

const (
	oldPub  = "gpub1pggj7ard9eg82cjtv4u52epjx56nzwgjyg9zqwpdwpd0f9fvqla089ndw5g9hcsufad77fml2vlu73fk8q8sh8v72cza5p"
	oldAddr = address("g1sp8v98h2gadm5jggtzz9w5ksexqn68ympsd68h")
	next1   = "gpub1pggj7ard9eg82cjtv4u52epjx56nzwgjyg9zpfswf76z89er8flnx374g7jv83fpmmlmcz6s7u5qzxgwwky6689rsdvv9w"
	proof1  = "ec48fe3581d1d28676a7426a89c8b25968ee2da9f2b0de9ee26b35111ab482c3c3dfcbd07bd8bec291f25e1550a57644ac1921089b204b25f5ea471ef5911c0c"
	next2   = "gpub1pggj7ard9eg82cjtv4u52epjx56nzwgjyg9zpgn9z4d3addqgfphsv74kwu3jrkzfvpjppqv7ew85w4j9zudl8cz6j3rkq"
	proof2  = "e24712cee76297e370aa1cfd9bfc5faf5544d7116505ca3ade80931ef7d2e1d400fba179a138038880302a10e4c6320ad34167f3f44ecb0e7a66fea55804ee02"
	secpPub = "gpub1pgfj7ard9eg82cjtv4u4xetrwqer2dntxyfzxz3pqvajs7crfynfdrpc80p4q0crmvp4h3ssheemh58859kf605w72wk2lt4rsc"
)

var operator = testutils.TestAddress("operator")

func register(cur realm) {
	testing.SetOriginCaller(operator)
	valopers.Register(cross(cur), "Alpha", "a valid description for the operator profile", "cloud", operator, oldPub)
}

func main(cur realm) {
	register(cur)
	testing.SetOriginCaller(operator)
	testing.SetRealm(testing.NewUserRealm(operator))
	valopers.AddToAuthList(cross(cur), operator, chain.PackageAddress("gno.land/r/gnops/valkeys"))

	testing.SetOriginCaller(oldAddr)
	testing.SetRealm(testing.NewUserRealm(oldAddr))
	valkeys.Announce(cross(cur), operator, next1, proof1)

	testing.SkipHeights(601)
	testing.SetOriginCaller(oldAddr)
	testing.SetRealm(testing.NewUserRealm(oldAddr))
	valkeys.Activate(cross(cur), operator, next1)
}

// Error:
// valkeys: only the operator address can activate

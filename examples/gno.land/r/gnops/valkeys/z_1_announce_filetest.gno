// PKGPATH: gno.land/r/zzannounce
//
// Step 1: the operator announces an ed25519 next key with a proof that is
// verified on chain, replaces it with a key type gno cannot verify (stored,
// marked unverified), then the current signing address announces again.
package zzannounce

import (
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

	println("message:", valkeys.ProofMessageFor(operator, next1))

	testing.SetOriginCaller(operator)
	testing.SetRealm(testing.NewUserRealm(operator))
	valkeys.Announce(cross(cur), operator, next1, proof1)
	a, _ := valkeys.GetAnnouncement(operator)
	println("next1:", string(a.Status), a.ProofVerified, a.NextAddr)

	// Replace: a type without an on-chain verifier is stored, not checked.
	valkeys.Announce(cross(cur), operator, secpPub, "abcd")
	a, _ = valkeys.GetAnnouncement(operator)
	println("secp:", string(a.Status), a.ProofVerified, a.NextTypeURL)

	// The current consensus key may announce too, as a tx signer.
	testing.SetOriginCaller(oldAddr)
	testing.SetRealm(testing.NewUserRealm(oldAddr))
	valkeys.Announce(cross(cur), operator, next2, proof2)
	a, _ = valkeys.GetAnnouncement(operator)
	println("next2:", string(a.Status), a.ProofVerified, a.OldSigningAddr == oldAddr)

	println(valkeys.Render(""))
}

// Output:
// message: gno.land/r/gnops/valkeys/v1
// chain_id=dev
// old_signing_address=g1sp8v98h2gadm5jggtzz9w5ksexqn68ympsd68h
// new_pubkey=gpub1pggj7ard9eg82cjtv4u52epjx56nzwgjyg9zpfswf76z89er8flnx374g7jv83fpmmlmcz6s7u5qzxgwwky6689rsdvv9w
// next1: announced true g1k2xvrccntns9hrt73mk9ce0g3xsn6778y2f96v
// secp: announced false /tm.PubKeySecp256k1
// next2: announced true true
// # Validator next keys
//
// Validators announce their next consensus key here before a coordinated switch. Proofs are verified on chain for ed25519 only; other types are stored for off-chain checking.
//
// **Ready:** 0 of 0 active validators have a pending announcement.
//
// Keys are shown by their address; the full next pubkey is in GetAnnouncement.
//
// | Valoper | Current key | Next key | Announced at | Proof | Status |
// |---|---|---|---|---|---|
// | [Alpha](/r/gnops/valopers:g1dacx2unpw3hhyh6lta047h6lta047h6l7tdt3w) | g1sp8v98h2gadm5jggtzz9w5ksexqn68ympsd68h | g1g68sg60dp4e4x789mcw04hfnzpgkhpew60xwy4 (PubKeyEd25519) | 123 | verified | announced at 123 |

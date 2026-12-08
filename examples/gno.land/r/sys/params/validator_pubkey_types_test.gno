package params

import (
	"strings"
	"testing"

	"gno.land/p/nt/urequire/v0"
	"gno.land/r/gov/dao"
)

func TestValidatorPubKeyTypesRequest(cur realm, t *testing.T) {
	testing.SetRealm(testing.NewUserRealm(g1user))
	const ed, secp = "/tm.PubKeyEd25519", "/tm.PubKeySecp256k1"
	urls := []string{secp, ed}
	pr := NewSetValidatorPubKeyTypesRequest(cur, urls)
	urls[0] = ed
	id := dao.MustCreateProposal(cross(cur), pr)
	dao.MustVoteOnProposal(cross(cur), dao.NewVoteRequest(dao.YesVote, dao.ProposalID(id)))
	dao.ExecuteProposal(cross(cur), id)
	urequire.Equal(t, secp+", "+ed, strings.Join(GetValidatorPubKeyTypesRequest(), ", "))

	testing.SetSysParamStrings("node", "valset", "pubkey_types", []string{ed})
	urequire.True(t, strings.Contains(Render(""), secp+", "+ed))

	pr = NewSetValidatorPubKeyTypesRequest(cur, []string{})
	urequire.Equal(t, "Clear the validator key type request.", pr.Description())
	id = dao.MustCreateProposal(cross(cur), pr)
	dao.MustVoteOnProposal(cross(cur), dao.NewVoteRequest(dao.YesVote, dao.ProposalID(id)))
	dao.ExecuteProposal(cross(cur), id)
	urequire.Equal(t, 0, len(GetValidatorPubKeyTypesRequest()))
}

func TestValidatorPubKeyTypesReserved(cur realm, t *testing.T) {
	const msg = "validator_pubkey_types is reserved for NewSetValidatorPubKeyTypesRequest"
	urls := []string{"/tm.PubKeyEd25519"}
	urequire.PanicsWithMessage(t, cur, msg, func() {
		NewSysParamStringsPropRequest(cur, "node", "p", "validator_pubkey_types", urls)
	})
	urequire.PanicsWithMessage(t, cur, msg, func() {
		NewSysParamStringsPropRequestAddWithTitle(cur, "node", "p", "validator_pubkey_types", "Add type", urls)
	})
}

package params

import (
	"chain"
	"strings"
	prms "sys/params"

	"gno.land/r/gov/dao"
)

const validatorPubKeyTypesKey = "validator_pubkey_types"

// GetValidatorPubKeyTypesRequest returns the ordered list requested by governance.
func GetValidatorPubKeyTypesRequest() []string {
	types, _ := prms.GetSysParamStrings(nodeModulePrefix, "p", validatorPubKeyTypesKey)
	return types
}

// NewSetValidatorPubKeyTypesRequest proposes the ordered consensus key types.
// An empty list clears the request.
func NewSetValidatorPubKeyTypesRequest(cur realm, typeURLs []string) dao.ProposalRequest {
	urls := append([]string(nil), typeURLs...)
	list := strings.Join(urls, ", ")
	callback := func(cur realm) error {
		prms.SetSysParamStrings(nodeModulePrefix, "p", validatorPubKeyTypesKey, urls)
		if len(urls) > 0 {
			chain.Emit("set_validator_pubkey_types", "types", list)
		}
		return nil
	}
	desc := "Allow validator key types in this order: " + list
	if len(urls) == 0 {
		desc = "Clear the validator key type request."
	}
	return dao.NewProposalRequest("Set validator key types", desc, dao.NewSimpleExecutor(0, cur, callback, ""))
}

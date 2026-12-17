// Package params provides functions for creating parameter executors that
// interface with the Params Keeper.
//
// This package enables setting various parameter types (such as strings,
// integers, booleans, and byte slices) through the GovDAO proposal mechanism.
// Each function returns an executor that, when called, sets the specified
// parameter in the Params Keeper.
//
// The executors are designed to be used within governance proposals to modify
// parameters dynamically. The integration with the GovDAO allows for parameter
// changes to be proposed and executed in a controlled manner, ensuring that
// modifications are subject to governance processes.
//
// Example usage:
//
//	// This executor can be used in a governance proposal to set the parameter.
//	pr := params.NewSysParamStringPropExecutor("bank", "p", "restricted_denoms")
package params

import (
	"chain"
	prms "sys/params"

	"gno.land/r/gov/dao"
)

// this is only used for emitting events.
func syskey(module, submodule, name string) string {
	return module + ":" + submodule + ":" + name
}

// assertNotValsetKey rejects governance proposals that target the
// node:valset:* key family. Those keys are reserved for the realm-side
// gate in r/sys/params/valset.gno (SetValsetProposal) which checks
// the immediate caller is gno.land/r/sys/validators/v0. Without this
// guard, a generic NewSysParam*PropRequest("node","valset",...) would
// let any GovDAO supermajority bypass the v0 authorization and write
// validator-set state directly.
func assertNotValsetKey(module, submodule string) {
	if module == "node" && submodule == "valset" {
		panic("node:valset:* is reserved for r/sys/validators/v0; use it instead of the generic factory")
	}
}

// assertNotRunSubmittersKey rejects generic proposals that target
// vm:p:run_submitters. Same shape as assertNotValsetKey above, and the same
// reason: the key has a realm-side gate the generic factory would walk past.
//
// An empty run_submitters means the MsgRun gate is OFF. So a non-empty list is
// the chain deciding who may run code, and a list that names nobody able to
// create a GovDAO proposal cannot be changed back -- creating a proposal needs
// MsgRun, because a ProposalRequest carries an Executor that MsgCall cannot
// build from string arguments. The dedicated ProposeSetRunSubmitters in
// run_submitters.gno refuses that list at proposal-creation time, where a human
// can still act on the refusal.
//
// Reserving the key rather than adding the check to all nine factories keeps
// the number of ways to write this parameter at one.
func assertNotRunSubmittersKey(module, submodule, name string) {
	if module == "vm" && submodule == "p" && name == runSubmittersKey {
		panic(runSubmittersKey + " is reserved for ProposeSetRunSubmitters in this realm; " +
			"use it instead of the generic factory")
	}
}

func NewSysParamStringPropRequest(cur realm, module, submodule, name, value string) dao.ProposalRequest {
	return newPropRequest(cur, module, submodule, name,
		func() { prms.SetSysParamString(module, submodule, name, value) },
		"",
	)
}

func NewSysParamInt64PropRequest(cur realm, module, submodule, name string, value int64) dao.ProposalRequest {
	return newPropRequest(cur, module, submodule, name,
		func() { prms.SetSysParamInt64(module, submodule, name, value) },
		"",
	)
}

func NewSysParamUint64PropRequest(cur realm, module, submodule, name string, value uint64) dao.ProposalRequest {
	return newPropRequest(cur, module, submodule, name,
		func() { prms.SetSysParamUint64(module, submodule, name, value) },
		"",
	)
}

func NewSysParamBoolPropRequest(cur realm, module, submodule, name string, value bool) dao.ProposalRequest {
	return newPropRequest(cur, module, submodule, name,
		func() { prms.SetSysParamBool(module, submodule, name, value) },
		"",
	)
}

func NewSysParamBytesPropRequest(cur realm, module, submodule, name string, value []byte) dao.ProposalRequest {
	return newPropRequest(cur, module, submodule, name,
		func() { prms.SetSysParamBytes(module, submodule, name, value) },
		"",
	)
}

func NewSysParamStringsPropRequest(cur realm, module, submodule, name string, value []string) dao.ProposalRequest {
	return newPropRequest(cur, module, submodule, name,
		func() { prms.SetSysParamStrings(module, submodule, name, value) },
		"",
	)
}

func NewSysParamStringsPropRequestWithTitle(cur realm, module, submodule, name, title string, value []string) dao.ProposalRequest {
	return newPropRequest(cur, module, submodule, name,
		func() { prms.SetSysParamStrings(module, submodule, name, value) },
		title,
	)
}

func NewSysParamStringsPropRequestAddWithTitle(cur realm, module, submodule, name, title string, value []string) dao.ProposalRequest {
	return newPropRequest(cur, module, submodule, name,
		func() { prms.UpdateSysParamStrings(module, submodule, name, value, true) },
		title,
	)
}
func NewSysParamStringsPropRequestRemoveWithTitle(cur realm, module, submodule, name, title string, value []string) dao.ProposalRequest {
	return newPropRequest(cur, module, submodule, name,
		func() { prms.UpdateSysParamStrings(module, submodule, name, value, false) },
		title,
	)
}
func newPropRequest(cur realm, module, submodule, name string, fn func(), title string) dao.ProposalRequest {
	// The reserved-key checks live here rather than in each factory. Every
	// generic factory returns through this one function, so a factory added
	// later cannot forget them. The dedicated setters for those keys build their
	// own request and never come here, which is what makes them the exception.
	assertNotValsetKey(module, submodule)
	assertNotRunSubmittersKey(module, submodule, name)
	if module == nodeModulePrefix && submodule == "p" && name == validatorPubKeyTypesKey {
		panic("validator_pubkey_types is reserved for NewSetValidatorPubKeyTypesRequest")
	}

	key := syskey(module, submodule, name)
	callback := func(cur realm) error {
		fn()
		chain.Emit("set", "key", key) // TODO document, make const, make consistent. 'k'??
		return nil
	}

	if title == "" {
		title = "Set new sys/params key"
	}

	e := dao.NewSimpleExecutor(0, cur, callback, "")

	return dao.NewProposalRequest(title, "This proposal wants to add a new key to sys/params: "+key, e)
}

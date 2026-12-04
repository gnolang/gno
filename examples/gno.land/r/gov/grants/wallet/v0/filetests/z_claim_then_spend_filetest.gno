// A wallet account does not bound what its owner does with a payment: the
// owner can claim a due payment and spend all of it in one transaction, so a
// freeze that executes afterwards finds nothing to protect. The brake is the
// review window before the payment, as for every grantee (see the ADR).

// PKGPATH: gno.land/r/test/cone
package cone

import (
	"chain"
	"chain/banker"
	"chain/runtime"
	"testing"
	"time"

	"gno.land/r/gov/dao"
	"gno.land/r/gov/dao/impl/v0"
	"gno.land/r/gov/dao/memberstore/v0"
	grants "gno.land/r/gov/grants/v0"
	wallet "gno.land/r/gov/grants/wallet/v0"
)

const (
	member   address = "g1jg8mtutu9khhfwc4nxmuhcpftf0pajdhfvsqf5"
	attacker address = "g1rfznvu6qfa0sc76cplk5wpqexvefqccjunady0"
)

func init(cur realm) {
	memberstore.Get(0, cur).DeleteAll()
	memberstore.Get(0, cur).SetTier(memberstore.T1)
	memberstore.Get(0, cur).SetMember(memberstore.T1, member, memberstore.NewMember(3))
	dao.UpdateImpl(cross(cur), dao.NewUpdateRequest(impl.NewGovDAO(), nil))
}

func bal(a address) int64 { return banker.NewReadonlyBanker().GetCoin(a, "ugnot") }

func skip(d time.Duration) {
	ctx := testing.GetContext()
	ctx.Time = ctx.Time.Add(d)
	testing.SetContext(ctx)
}

func main(cur realm) {
	testing.SetRealm(testing.NewUserRealm(member))
	wallet.Open(cross(cur), "cone")
	id := wallet.Apply(cross(cur), "cone", "T", "A pitch.", "all: 10", 0)
	testing.IssueCoins(grants.Address(), chain.NewCoins(chain.NewCoin("ugnot", 10_000_000)))
	pid := dao.MustCreateProposal(cross(cur), grants.NewApproveRequest(cross(cur), id, "Reviewed.", ""))
	dao.MustVoteOnProposalSimple(cross(cur), int64(pid), "YES")
	println("approved:", dao.ExecuteProposal(cross(cur), pid))
	wallet.Report(cross(cur), "cone", id, "Done.", "")
	skip(14 * 24 * time.Hour)

	// One transaction, as one MsgRun would run it: claim, then spend it all.
	h := runtime.ChainHeight()
	grants.Claim(cross(cur), id)
	wallet.Spend(cross(cur), "cone", attacker, "10", "anything")
	println("same height:", runtime.ChainHeight() == h, "account:", bal(wallet.Address("cone")), "attacker:", bal(attacker))

	fz := dao.MustCreateProposal(cross(cur), grants.NewFreezeRequest(cross(cur), "gno.land/r/gov/grants/wallet/v0#cone", true, "Diverted."))
	dao.MustVoteOnProposalSimple(cross(cur), int64(fz), "YES")
	println("frozen:", dao.ExecuteProposal(cross(cur), fz), "account:", bal(wallet.Address("cone")), "attacker:", bal(attacker))
}

// Output:
// approved: true
// same height: true account: 0 attacker: 10000000
// frozen: true account: 0 attacker: 10000000

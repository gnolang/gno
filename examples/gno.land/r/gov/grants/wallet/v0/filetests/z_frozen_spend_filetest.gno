// A frozen account cannot spend, even what is already in it.

// PKGPATH: gno.land/r/test/walletfrozen
package walletfrozen

import (
	"chain"
	"testing"

	"gno.land/r/gov/dao"
	"gno.land/r/gov/dao/impl/v0"
	"gno.land/r/gov/dao/memberstore/v0"
	grants "gno.land/r/gov/grants/v0"
	wallet "gno.land/r/gov/grants/wallet/v0"
)

const member address = "g1jg8mtutu9khhfwc4nxmuhcpftf0pajdhfvsqf5"

func init(cur realm) {
	memberstore.Get(0, cur).DeleteAll()
	memberstore.Get(0, cur).SetTier(memberstore.T1)
	memberstore.Get(0, cur).SetMember(memberstore.T1, member, memberstore.NewMember(3))
	dao.UpdateImpl(cross(cur), dao.NewUpdateRequest(impl.NewGovDAO(), nil))
}

func main(cur realm) {
	testing.SetRealm(testing.NewUserRealm(member))
	wallet.Open(cross(cur), "team")
	wallet.Apply(cross(cur), "team", "Team", "A pitch.", "Done: 1", 0)
	testing.IssueCoins(wallet.Address("team"), chain.NewCoins(chain.NewCoin("ugnot", 1_000_000)))
	pid := dao.MustCreateProposal(cross(cur), grants.NewFreezeRequest(cross(cur), "gno.land/r/gov/grants/wallet/v0#team", true, "Spends do not match the reports."))
	dao.MustVoteOnProposalSimple(cross(cur), int64(pid), "YES")
	println("frozen:", dao.ExecuteProposal(cross(cur), pid))
	wallet.Spend(cross(cur), "team", "g1rfznvu6qfa0sc76cplk5wpqexvefqccjunady0", "1", "while frozen")
}

// Output:
// frozen: true

// Error:
// GovDAO froze account team

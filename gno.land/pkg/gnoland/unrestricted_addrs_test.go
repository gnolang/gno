package gnoland

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/gno.land/pkg/gnoland/ugnot"
	bft "github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	"github.com/gnolang/gno/tm2/pkg/sdk/auth"
	"github.com/gnolang/gno/tm2/pkg/sdk/bank"
	"github.com/gnolang/gno/tm2/pkg/sdk/params"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store"
	storebptree "github.com/gnolang/gno/tm2/pkg/store/bptree"
)

// Governance can hand out and take back the token-lock whitelist by writing
// unrestricted_addrs. bank.canSendCoins reads the resulting bit to decide who
// may move a restricted denom, so the revoke half is the one with teeth.
//
// Tested here rather than in auth, where the change is implemented: it skips
// any account that is not an AccountUnrestricter, and std.BaseAccount -- what
// auth's own tests are built on -- is not one. A test written there would pass
// over every address and prove nothing. *GnoAccount is the type that carries
// the bit in production.
func TestUnrestrictedAddrsParamGrantsAndRevokes(t *testing.T) {
	t.Parallel()

	db := memdb.NewMemDB()
	mainKey := store.NewStoreKey("mainKey")
	ms := store.NewCommitMultiStore(db)
	ms.MountStoreWithDB(mainKey, storebptree.FastStoreConstructor, db)
	require.NoError(t, ms.LoadLatestVersion())
	ctx := sdk.NewContext(sdk.RunTxModeDeliver, ms.MultiCacheWrap(), &bft.Header{ChainID: "test"}, log.NewNoopLogger())

	prmk := params.NewParamsKeeper(mainKey)
	acck := auth.NewAccountKeeper(mainKey, prmk.ForModule(auth.ModuleName), ProtoGnoAccount, std.ProtoBaseSessionAccount)
	bankk := bank.NewBankKeeper(acck, prmk.ForModule(bank.ModuleName), mainKey, []string{ugnot.Denom})
	prmk.Register(auth.ModuleName, acck)
	prmk.Register(bank.ModuleName, bankk)

	revoked := crypto.AddressFromPreimage([]byte("was-unrestricted"))
	granted := crypto.AddressFromPreimage([]byte("newly-unrestricted"))
	for _, addr := range []crypto.Address{revoked, granted} {
		acck.SetAccount(ctx, acck.NewAccountWithAddress(ctx, addr))
	}

	whitelisted := func(t *testing.T, addr crypto.Address) bool {
		t.Helper()
		acc := acck.GetAccount(ctx, addr)
		require.NotNil(t, acc)
		u, ok := acc.(std.AccountUnrestricter)
		require.True(t, ok, "the account must carry the token-lock attributes")
		return u.IsTokenLockWhitelisted()
	}

	// Start with one address already holding the privilege, which is the state
	// the params say is current.
	acc := acck.GetAccount(ctx, revoked)
	acc.(std.AccountUnrestricter).SetTokenLockWhitelisted(true)
	acck.SetAccount(ctx, acc)
	require.True(t, whitelisted(t, revoked))
	require.False(t, whitelisted(t, granted))

	p := auth.DefaultParams()
	p.UnrestrictedAddrs = []crypto.Address{revoked}
	// Both are needed: WillSetParam re-validates the struct it reads from the
	// store, and the change itself takes the previous set from the context.
	require.NoError(t, acck.SetParams(ctx, p))
	ctx = ctx.WithValue(auth.AuthParamsContextKey{}, p)

	// The write governance makes: replace the set with a different address.
	acck.WillSetParam(ctx, "p:unrestricted_addrs", []string{granted.String()})

	assert.False(t, whitelisted(t, revoked),
		"an address dropped from unrestricted_addrs must lose the whitelist bit")
	assert.True(t, whitelisted(t, granted),
		"an address added to unrestricted_addrs must gain the whitelist bit")
}

// newUnrestrictedAddrsEnv returns a context and keeper on a fresh store where
// listed is the stored list, each with its bit set, and others are plain accounts.
func newUnrestrictedAddrsEnv(t *testing.T, listed, others []crypto.Address) (sdk.Context, auth.AccountKeeper) {
	t.Helper()

	env := setupTestEnv()
	ctx, acck := env.ctx, env.acck

	for _, addr := range others {
		acck.SetAccount(ctx, acck.NewAccountWithAddress(ctx, addr))
	}
	for _, addr := range listed {
		if acck.GetAccount(ctx, addr) != nil {
			continue // an address listed twice still has one account
		}
		acc := acck.NewAccountWithAddress(ctx, addr)
		acc.(std.AccountUnrestricter).SetTokenLockWhitelisted(true)
		acck.SetAccount(ctx, acc)
	}
	p := auth.DefaultParams()
	p.UnrestrictedAddrs = listed
	require.NoError(t, acck.SetParams(ctx, p))
	// A new cache layer: a read of what this one holds would charge no gas.
	return ctx.WithMultiStore(ctx.MultiStore().MultiCacheWrap()), acck
}

// Repeated because a walk in map order passes on some runs: a refused list must
// charge nothing on every validator.
func TestUnrestrictedAddrsRefusedListTouchesNoAccount(t *testing.T) {
	t.Parallel()

	member := crypto.AddressFromPreimage([]byte("member"))
	stored := crypto.AddressFromPreimage([]byte("stored"))
	for range 64 {
		ctx, acck := newUnrestrictedAddrsEnv(t, []crypto.Address{stored}, []crypto.Address{member})
		meter := store.NewInfiniteGasMeter()
		require.PanicsWithValue(t, "invalid address: invalid separator index -1", func() {
			acck.WillSetParam(ctx.WithGasMeter(meter), "p:unrestricted_addrs", []string{member.String(), "notanaddress"})
		})
		require.Zero(t, meter.GasConsumed())
		require.False(t, acck.GetAccount(ctx, member).(std.AccountUnrestricter).IsTokenLockWhitelisted())
		require.True(t, acck.GetAccount(ctx, stored).(std.AccountUnrestricter).IsTokenLockWhitelisted())
	}
}

// The refusal's text enters the block's results hash, so two entries failing
// with different errors must always report the first one's.
func TestUnrestrictedAddrsRefusalReportsFirstBadEntry(t *testing.T) {
	t.Parallel()

	const (
		noSeparator = "notanaddress"
		badChecksum = "g1c0j899h88nwyvnzvh5jagpq6fkkyuj76nld6tq"
	)
	cases := []struct {
		list []string
		want string
	}{
		{[]string{noSeparator, badChecksum}, "invalid address: invalid separator index -1"},
		{[]string{badChecksum, noSeparator}, "invalid address: invalid checksum (expected (bech32=nld6t0, bech32m=nld6t0xrakwd), got nld6tq)"},
	}
	for _, tc := range cases {
		for range 64 {
			ctx, acck := newUnrestrictedAddrsEnv(t, nil, nil)
			require.PanicsWithValue(t, tc.want, func() {
				acck.WillSetParam(ctx, "p:unrestricted_addrs", tc.list)
			})
		}
	}
}

// An entry the list keeps is neither read nor written.
func TestUnrestrictedAddrsKeptEntriesChargeNothing(t *testing.T) {
	t.Parallel()

	member := crypto.AddressFromPreimage([]byte("member"))
	other := crypto.AddressFromPreimage([]byte("other"))
	ctx, acck := newUnrestrictedAddrsEnv(t, []crypto.Address{member, other}, nil)
	meter := store.NewInfiniteGasMeter()
	acck.WillSetParam(ctx.WithGasMeter(meter), "p:unrestricted_addrs", []string{member.String(), other.String()})
	require.Zero(t, meter.GasConsumed())
	require.True(t, acck.GetAccount(ctx, member).(std.AccountUnrestricter).IsTokenLockWhitelisted())
}

// refundCounter counts gas refunds: the store refunds a key's earlier write
// charge each time the key is written again.
type refundCounter struct {
	store.GasMeter
	refunds int
}

func (m *refundCounter) RefundGas(amount store.Gas, descriptor string) {
	m.refunds++
	m.GasMeter.RefundGas(amount, descriptor)
}

// Validate accepts a list naming one address twice, and a plain set proposal
// stores it as written. Granting or revoking it must charge what one entry
// charges and write the account once, since the account changes once either way.
func TestUnrestrictedAddrsRepeatedEntryChargesOnce(t *testing.T) {
	t.Parallel()

	member := crypto.AddressFromPreimage([]byte("member"))
	writeGas := func(ctx sdk.Context, acck auth.AccountKeeper, list []string) int64 {
		meter := &refundCounter{GasMeter: store.NewInfiniteGasMeter()}
		acck.WillSetParam(ctx.WithGasMeter(meter), "p:unrestricted_addrs", list)
		require.Zero(t, meter.refunds, "an account was written more than once")
		return meter.GasConsumed()
	}

	ctx, acck := newUnrestrictedAddrsEnv(t, nil, []crypto.Address{member})
	once := writeGas(ctx, acck, []string{member.String()})
	ctx, acck = newUnrestrictedAddrsEnv(t, nil, []crypto.Address{member})
	twice := writeGas(ctx, acck, []string{member.String(), member.String()})
	require.NotZero(t, once)
	require.Equal(t, once, twice, "granting [member, member]")
	require.True(t, acck.GetAccount(ctx, member).(std.AccountUnrestricter).IsTokenLockWhitelisted())

	ctx, acck = newUnrestrictedAddrsEnv(t, []crypto.Address{member}, nil)
	once = writeGas(ctx, acck, []string{})
	ctx, acck = newUnrestrictedAddrsEnv(t, []crypto.Address{member, member}, nil)
	twice = writeGas(ctx, acck, []string{})
	require.NotZero(t, once)
	require.Equal(t, once, twice, "revoking a stored [member, member]")
	require.False(t, acck.GetAccount(ctx, member).(std.AccountUnrestricter).IsTokenLockWhitelisted())
}

// A listed address may have no account yet: granting or revoking it is a no-op
// that creates none.
func TestUnrestrictedAddrsAddressWithoutAccount(t *testing.T) {
	t.Parallel()

	fresh := crypto.AddressFromPreimage([]byte("fresh"))
	ctx, acck := newUnrestrictedAddrsEnv(t, nil, nil)
	require.NotPanics(t, func() {
		acck.WillSetParam(ctx, "p:unrestricted_addrs", []string{fresh.String()})
	})
	require.Nil(t, acck.GetAccount(ctx, fresh))

	p := auth.DefaultParams()
	p.UnrestrictedAddrs = []crypto.Address{fresh}
	require.NoError(t, acck.SetParams(ctx, p))
	require.NotPanics(t, func() {
		acck.WillSetParam(ctx, "p:unrestricted_addrs", []string{})
	})
	require.Nil(t, acck.GetAccount(ctx, fresh))
}

package vm

import (
	"strings"
	"testing"

	"github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store"
	"github.com/stretchr/testify/require"
)

// Profiling a real on-chain tx through the keeper. Unlike the gno test
// surface, the on-chain path shares one meter across every dimension, so
// wrapping it once at MakeGnoTransactionStore captures cpu, alloc, AND store
// gas, and the profile reconciles exactly with the tx meter.
func TestVMKeeperGasProfile(t *testing.T) {
	env := setupTestEnv()

	// Simulate ante-handler gas already charged before the tx boundary.
	base := env.ctx.WithGasMeter(store.NewInfiniteGasMeter())
	base.GasMeter().ConsumeGas(12_345, "txSize")

	pctx, prof := WithGasProfile(base)
	ctx := env.vmk.MakeGnoTransactionStore(pctx)

	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)

	const pkgPath = "gno.land/r/test"
	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		{Name: "test.gno", Body: `package test

var data []int

func Append(cur realm, n int) int {
	for i := 0; i < n; i++ {
		data = append(data, i)
	}
	return len(data)
}`},
	}
	require.NoError(t, env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, pkgPath, files)))

	res, err := env.vmk.Call(ctx, NewMsgCall(addr, nil, pkgPath, "Append", []string{"40"}))
	require.NoError(t, err)
	require.Contains(t, res, "40")

	tot := prof.Totals()
	require.Positive(t, tot.CPU, "cpu gas captured")
	require.Positive(t, tot.Alloc, "alloc gas captured")
	require.Positive(t, tot.Store, "store gas captured on-chain")
	require.Equal(t, int64(12_345), tot.Other, "(ante) snapshot booked into the tree")

	// Reconciliation: the whole tree (ante + all dimensions minus refunds)
	// equals the tx meter's total. Nothing dropped or double-counted.
	net := tot.CPU + tot.Alloc + tot.Store + tot.Other - tot.Refund
	require.Equal(t, ctx.GasMeter().GasConsumed(), net,
		"profile reconciles with the tx meter")

	// Attribution: the called function is a nested node with gas of its own,
	// and the (ante) snapshot sits directly under the root.
	appended := prof.Node("gno.land/r/test.Append")
	require.NotNil(t, appended, "called function present in the tree")
	require.Positive(t, appended.Depth, "attributed under a caller, not the root")
	require.Positive(t, appended.Gross(), "charged gas of its own")

	ante := prof.Node("(ante)")
	require.NotNil(t, ante, "(ante) snapshot node present")
	require.Equal(t, "(root)", ante.Parent, "(ante) booked directly under the root")
}

// Without WithGasProfile, MakeGnoTransactionStore installs no wrapper, so tx
// execution is byte-identical to production (no profiling overhead, no change).
func TestVMKeeperGasProfile_offByDefault(t *testing.T) {
	env := setupTestEnv()
	require.Nil(t, getGasProfiler(env.ctx), "no profiler on a plain ctx")
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx.WithGasMeter(store.NewInfiniteGasMeter()))
	// The meter is not a profiling wrapper.
	_, wrapped := ctx.GasMeter().(interface{ Unwrap() store.GasMeter })
	require.False(t, wrapped, "no wrapper installed without WithGasProfile")
}

// Profiling must be observation-only: the same tx consumes identical gas with
// and without the profiler. Gas is deterministic across fresh envs.
func TestVMKeeperGasProfile_observationOnly(t *testing.T) {
	run := func(profile bool) int64 {
		env := setupTestEnv()
		base := env.ctx.WithGasMeter(store.NewInfiniteGasMeter())
		if profile {
			base, _ = WithGasProfile(base)
		}
		ctx := env.vmk.MakeGnoTransactionStore(base)
		addr := crypto.AddressFromPreimage([]byte("addr1"))
		acc := env.acck.NewAccountWithAddress(ctx, addr)
		env.acck.SetAccount(ctx, acc)
		env.bankk.SetCoins(ctx, addr, initialBalance)
		files := []*std.MemFile{
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest("gno.land/r/test")},
			{Name: "test.gno", Body: `package test

var data []int

func Append(cur realm, n int) int {
	for i := 0; i < n; i++ {
		data = append(data, i)
	}
	return len(data)
}`},
		}
		require.NoError(t, env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, "gno.land/r/test", files)))
		_, err := env.vmk.Call(ctx, NewMsgCall(addr, nil, "gno.land/r/test", "Append", []string{"40"}))
		require.NoError(t, err)
		return ctx.GasMeter().GasConsumed()
	}
	require.Equal(t, run(false), run(true), "profiling must not change gas consumed")
}

// The Run handler uses TWO profiler-driven machines (RunMemPackage +
// RunMainMaybeCrossing) sharing one cursor across a Release()-boundary reset.
// Profile a MsgRun and confirm both machines contribute to one reconciling tree.
func TestVMKeeperGasProfile_Run(t *testing.T) {
	env := setupTestEnv()
	base := env.ctx.WithGasMeter(store.NewInfiniteGasMeter())
	base.GasMeter().ConsumeGas(9_000, "txSize")
	pctx, prof := WithGasProfile(base)
	ctx := env.vmk.MakeGnoTransactionStore(pctx)

	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)

	files := []*std.MemFile{
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest("gno.land/r/test")},
		{Name: "script.gno", Body: `package main

func main() {
	s := 0
	for i := 0; i < 100; i++ {
		s += i
	}
	println(s)
}
`},
	}
	res, err := env.vmk.Run(ctx, NewMsgRun(addr, std.MustParseCoins(""), files))
	require.NoError(t, err)
	require.Contains(t, res, "4950")

	tot := prof.Totals()
	require.Positive(t, tot.CPU, "cpu captured across both Run machines")
	require.Equal(t, int64(9_000), tot.Other, "(ante) snapshot booked")
	net := tot.CPU + tot.Alloc + tot.Store + tot.Other - tot.Refund
	require.Equal(t, ctx.GasMeter().GasConsumed(), net, "Run profile reconciles with the tx meter")

	// MsgRun executes in an ephemeral realm whose path embeds the caller's
	// address, so match the frame by suffix rather than hardcoding it.
	var mainGross int64
	var found bool
	for _, n := range prof.Nodes() {
		if strings.HasSuffix(n.Func, "/run.main") {
			mainGross, found = n.Gross(), true
			break
		}
	}
	require.True(t, found, "run.main present in the tree")
	require.Positive(t, mainGross, "main() attributed with gas")
}

// MsgAddPackage runs the sys/cla (and sys/names) check on a machine of its
// own. That machine must drive the profiler's cursor too, or the check's gas
// is all booked to (root) with no frames.
func TestVMKeeperGasProfile_addPackageChecks(t *testing.T) {
	env := setupTestEnv()
	base := env.ctx.WithGasMeter(store.NewInfiniteGasMeter())
	pctx, prof := WithGasProfile(base)
	ctx := env.vmk.MakeGnoTransactionStore(pctx)

	addr := crypto.AddressFromPreimage([]byte("addr1"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	env.bankk.SetCoins(ctx, addr, initialBalance)

	// Deploy a stub CLA realm at the default SysCLAPkgPath; while it does not
	// exist the check is skipped (bootstrap), so this deploy itself runs no check.
	claPath := env.vmk.GetParams(ctx).SysCLAPkgPath
	require.NotEmpty(t, claPath)
	require.NoError(t, env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, claPath, []*std.MemFile{
		{Name: "cla.gno", Body: `package cla

func HasValidSignature(addr string) bool { return true }`},
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(claPath)},
	})))
	require.Nil(t, prof.Node(claPath+".HasValidSignature"))

	const pkgPath = "gno.land/r/test/checked"
	require.NoError(t, env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, pkgPath, []*std.MemFile{
		{Name: "checked.gno", Body: `package checked

func Hello(cur realm) string { return "hello" }`},
		{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
	})))

	check := prof.Node(claPath + ".HasValidSignature")
	require.NotNil(t, check, "the CLA check's call frame is in the tree")
	require.Positive(t, check.Gross(), "the CLA check's gas is booked to it")
}

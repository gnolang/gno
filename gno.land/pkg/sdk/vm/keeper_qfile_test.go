package vm

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/gnolang/gno/gno.land/pkg/gnoland/ugnot"
	"github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// assertLinear requires run(large), returning at least 1.9 times run(small)'s bytes,
// to allocate under three times as much. It returns run(small).
func assertLinear(t *testing.T, run func(arg string) string, small, large string) string {
	t.Helper()
	var smallRes, largeRes string
	smallAlloc := allocated(func() { smallRes = run(small) })
	largeAlloc := allocated(func() { largeRes = run(large) })
	require.Greater(t, len(largeRes), len(smallRes)*19/10)
	t.Logf("%s: %d bytes allocated; %s: %d", small, smallAlloc, large, largeAlloc)
	assert.Less(t, largeAlloc, 3*smallAlloc)
	return smallRes
}

// allocated returns the process-wide bytes allocated while fn runs, so
// callers compare two runs rather than assert a ceiling.
func allocated(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func TestQueryFile_ListingLinear(t *testing.T) {
	const n = 2000
	env := setupTestEnv()
	ctx := env.vmk.MakeGnoTransactionStore(env.ctx)
	addr := crypto.AddressFromPreimage([]byte("files"))
	env.acck.SetAccount(ctx, env.acck.NewAccountWithAddress(ctx, addr))
	env.bankk.SetCoins(ctx, addr, std.MustParseCoins(ugnot.ValueString(1_000_000_000)))

	deploy := func(name string, count int) []string {
		pkgPath := "gno.land/r/test/" + name
		files := make([]*std.MemFile, 0, count+1)
		for i := range count {
			files = append(files, &std.MemFile{Name: fmt.Sprintf("f%05d.gno", i), Body: "package " + name + "\n"})
		}
		files = append(files, &std.MemFile{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)})
		msg := NewMsgAddPackage(addr, pkgPath, files)
		msg.MaxDeposit = std.MustParseCoins(ugnot.ValueString(500_000_000))
		require.NoError(t, env.vmk.AddPackage(ctx, msg))
		names := make([]string, len(files))
		for i, f := range files {
			names[i] = f.Name
		}
		return names
	}
	smallNames := deploy("few", n)
	deploy("many", 2*n)
	env.vmk.CommitGnoTransactionStore(ctx)

	listing := assertLinear(t, func(pkgPath string) string {
		res, err := env.vmk.QueryFile(env.ctx, pkgPath)
		require.NoError(t, err)
		return res
	}, "gno.land/r/test/few", "gno.land/r/test/many")
	assert.Equal(t, strings.Join(smallNames, "\n"), listing)
}

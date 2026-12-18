package vm

import (
	"strings"
	"testing"

	"github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sort and encoding/binary are gno 0.10: a 0.9 and a 0.10 realm both sort
// and encode their own stored data, and neither writes another realm's data.
func TestVMKeeperStdlibV10SortBinary(t *testing.T) {
	env := setupTestEnv()
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	{
		ctx := env.vmk.MakeGnoTransactionStore(env.ctx)
		env.acck.SetAccount(ctx, env.acck.NewAccountWithAddress(ctx, addr))
		env.bankk.SetCoins(ctx, addr, initialBalance)
		env.vmk.CommitGnoTransactionStore(ctx)
	}
	deploy := func(path, mod, body string) error {
		ctx := env.vmk.MakeGnoTransactionStore(env.ctx)
		err := env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, path, []*std.MemFile{
			{Name: "gnomod.toml", Body: mod},
			{Name: "z.gno", Body: body},
		}))
		if err == nil {
			env.vmk.CommitGnoTransactionStore(ctx)
		}
		return err
	}
	call := func(path, fn string) (string, int64, error) {
		gm := types.NewInfiniteGasMeter()
		ctx := env.vmk.MakeGnoTransactionStore(env.ctx.WithGasMeter(gm))
		if strings.HasSuffix(fn, "()") { // non-crossing: query
			res, err := env.vmk.QueryEval(ctx, path, fn)
			return res, gm.GasConsumed(), err
		}
		res, err := env.vmk.Call(ctx, NewMsgCall(addr, nil, path, fn, nil))
		if err == nil {
			env.vmk.CommitGnoTransactionStore(ctx)
		}
		return res, gm.GasConsumed(), err
	}

	const a10 = "gno.land/r/pilot/a10"
	require.NoError(t, deploy(a10, gnolang.GenGnoModV3(a10), `package a10

import (
	"encoding/binary"
	"sort"
)

var Ints = []int{3, 1, 2}
var words = []string{"ccc", "a", "bb"}
var buf = make([]byte, 2)
var counted = &counting{s: []int{1, 2}}

type byLen []string

func (s byLen) Len() int           { return len(s) }
func (s byLen) Less(i, j int) bool { return len(s[i]) < len(s[j]) }
func (s mut byLen) Swap(i, j int)  { s[i], s[j] = s[j], s[i] }

type counting struct {
	s mut []int
	n int
}

func (c mut *counting) Len() int           { return len(c.s) }
func (c mut *counting) Less(i, j int) bool { c.n++; return c.s[i] < c.s[j] }
func (c mut *counting) Swap(i, j int)      { c.s[i], c.s[j] = c.s[j], c.s[i] }

func Ints3() int { return Ints[0]*100 + Ints[1]*10 + Ints[2] }

func SortInts(cur realm) int  { sort.Ints(Ints); return Ints3() }
func IntsSorted() bool        { return sort.IntsAreSorted(Ints) }
func SortWords(cur realm) string { sort.Sort(byLen(words)); return words[0] + words[1] + words[2] }
func WordsSorted() bool       { return sort.IsSorted(byLen(words)) }
func Search(cur realm) int {
	calls := 0
	i := sort.Search(len(Ints), func(i int) bool { calls++; return Ints[i] >= 2 })
	return i*10 + calls
}
func Put(cur realm) int { binary.BigEndian.PutUint16(buf, 0x0102); return int(buf[0])*10 + int(buf[1]) }
func PutIface(cur realm) int {
	var bo binary.ByteOrder = binary.LittleEndian
	bo.PutUint16(buf, 0x0304)
	return int(buf[0])*10 + int(buf[1])
}
func Append(cur realm) int { buf = binary.BigEndian.AppendUint16(buf, 0x0506); return len(buf) }
func Reverse(cur realm) int { sort.Sort(sort.Reverse(sort.IntSlice(Ints))); return Ints[0]*100 + Ints[1]*10 + Ints[2] }
func RevSorted(cur realm) bool { return sort.IsSorted(sort.Reverse(sort.IntSlice(Ints))) }
func SortCounted(cur realm) int { sort.Sort(counted); return counted.n }
// A Less that writes, reached through IsSorted's plain interface, runs read-only.
func IsSortedCounted(cur realm) bool { return sort.IsSorted(counted) }
`))

	const b09 = "gno.land/r/pilot/b09"
	require.NoError(t, deploy(b09, gnolang.GenGnoModLatest(b09), `package b09

import (
	"encoding/binary"
	"sort"

	"gno.land/r/pilot/a10"
)

var Ints = []int{3, 1, 2}
var buf = make([]byte, 2)

type byLen []string

func (s byLen) Len() int           { return len(s) }
func (s byLen) Less(i, j int) bool { return len(s[i]) < len(s[j]) }
func (s byLen) Swap(i, j int)      { s[i], s[j] = s[j], s[i] }

var words = []string{"ccc", "a", "bb"}

func SortInts(cur realm) int { sort.Ints(Ints); return Ints[0]*100 + Ints[1]*10 + Ints[2] }
func SortWords(cur realm) string { sort.Sort(byLen(words)); return words[0] + words[1] + words[2] }
func Search(cur realm) int {
	calls := 0
	i := sort.Search(len(Ints), func(i int) bool { calls++; return Ints[i] >= 2 })
	return i*10 + calls
}
func Put(cur realm) int { binary.BigEndian.PutUint16(buf, 0x0102); return int(buf[0])*10 + int(buf[1]) }
func PutIface(cur realm) int {
	var bo binary.ByteOrder = binary.LittleEndian
	bo.PutUint16(buf, 0x0304)
	return int(buf[0])*10 + int(buf[1])
}
func Append(cur realm) int { buf = binary.BigEndian.AppendUint16(buf, 0x0506); return len(buf) }
// Another realm's data: refused at run time, as before.
func Reverse(cur realm) int { sort.Sort(sort.Reverse(sort.IntSlice(Ints))); return Ints[0]*100 + Ints[1]*10 + Ints[2] }
func RevSorted(cur realm) bool { return sort.IsSorted(sort.Reverse(sort.IntSlice(Ints))) }
func SortA10(cur realm) int { sort.Ints(a10.Ints); return 0 }
func Bytes() []byte { return buf }
`))

	for _, c := range []struct{ path, fn, want, wantErr string }{
		{a10, "SortInts", "(123 int)", ""},
		{a10, "IntsSorted()", "(true bool)", ""},
		{a10, "SortWords", `("abbccc" string)`, ""},
		{a10, "WordsSorted()", "(true bool)", ""},
		{a10, "Search", "(12 int)", ""},
		{a10, "Put", "(12 int)", ""},
		{a10, "PutIface", "(43 int)", ""},
		{a10, "Append", "(4 int)", ""},
		{a10, "Reverse", "(321 int)", ""},
		{a10, "RevSorted", "(true bool)", ""},
		{a10, "SortCounted", "(1 int)", ""},
		{a10, "IsSortedCounted", "", "called through plain interface sort.Interface"},
		{b09, "SortInts", "(123 int)", ""},
		{b09, "SortWords", `("abbccc" string)`, ""},
		{b09, "Search", "(12 int)", ""},
		{b09, "Put", "(12 int)", ""},
		{b09, "PutIface", "(43 int)", ""},
		{b09, "Append", "(4 int)", ""},
		{b09, "Reverse", "(321 int)", ""},
		{b09, "RevSorted", "(true bool)", ""},
		{b09, "SortA10", "", "readonly"},
	} {
		res, gas, err := call(c.path, c.fn)
		t.Logf("%s.%s gas=%d res=%q err=%v", c.path, c.fn, gas, res, err)
		if c.wantErr != "" {
			if assert.Error(t, err, c.fn) {
				assert.Contains(t, err.Error(), c.wantErr, c.fn)
			}
			continue
		}
		if assert.NoError(t, err, c.fn) {
			assert.Contains(t, res, c.want, c.fn)
		}
	}

	// A 0.10 realm cannot hand sort or binary data it may not write.
	for i, c := range []struct{ name, body, wantErr string }{
		{"foreign slice to sort.Ints", `import ("sort"; "gno.land/r/pilot/b09")
func F(cur realm) { sort.Ints(b09.Ints) }`, "read-only"},
		{"foreign slice to PutUint16", `import ("encoding/binary"; "gno.land/r/pilot/b09")
func F(cur realm) { binary.BigEndian.PutUint16([]byte(nil), 1); binary.LittleEndian.PutUint16(b09.Bytes(), 1) }`, "read-only"},
		{"foreign slice through ByteOrder", `import ("encoding/binary"; "gno.land/r/pilot/b09")
func F(cur realm) { var bo binary.ByteOrder = binary.BigEndian; bo.PutUint16(b09.Bytes(), 1) }`, "read-only"},
		{"own global from non-crossing func", `import "sort"
var xs = []int{2, 1}
func F() { sort.Ints(xs) }`, "read-only"},
		{"foreign value through sort.Sort", `import ("sort"; "gno.land/r/pilot/a10")
func F(cur realm) { sort.Sort(sort.IntSlice(a10.Ints)) }`, "mut receiver"},
	} {
		name := "bad" + string(rune('a'+i))
		path := "gno.land/r/pilot/" + name
		err := deploy(path, gnolang.GenGnoModV3(path), "package "+name+"\n\n"+c.body+"\n")
		t.Logf("%s: %v", c.name, err)
		if assert.Error(t, err, c.name) {
			assert.Contains(t, err.Error(), c.wantErr, c.name)
		}
	}
}

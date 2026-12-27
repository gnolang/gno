package vm

import (
	"strings"
	"testing"

	"github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/log"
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

type byLen []string

func (s byLen) Len() int           { return len(s) }
func (s byLen) Less(i, j int) bool { return len(s[i]) < len(s[j]) }
func (s mut byLen) Swap(i, j int)  { s[i], s[j] = s[j], s[i] }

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
func F(cur realm) { sort.Sort(sort.IntSlice(a10.Ints)) }`, "read-only"},
		{"mut Less cannot satisfy sort.Interface", `import "sort"
type counting struct { s mut []int; n int }
func (c *counting) Len() int { return len(c.s) }
func (c mut *counting) Less(i, j int) bool { c.n++; return c.s[i] < c.s[j] }
func (c mut *counting) Swap(i, j int) { c.s[i], c.s[j] = c.s[j], c.s[i] }
func F(cur realm) { sort.Sort(&counting{s: []int{2, 1}}) }`, "method Less requires a mut receiver, but interface method is read-only"},
		{"plain sort.Interface cannot call mut Swap", `import "sort"
func F(cur realm) { var x sort.Interface = sort.IntSlice([]int{2, 1}); x.Swap(0, 1) }`, "cannot call mut method Swap on read-only sort.Interface (requires mut sort.Interface)"},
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

// TestVMKeeperStdlibV10FullCoverage verifies key cross-package interfaces,
// buffer-cap safety, linear url.ParseQuery, csv.ReadAll mutability, and
// cross-realm write isolation across the migrated gno 0.10 standard libraries.
func TestVMKeeperStdlibV10FullCoverage(t *testing.T) {
	env := setupTestEnv()
	addr := crypto.AddressFromPreimage([]byte("addr2"))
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
	call := func(path, fn string) (string, error) {
		gm := types.NewInfiniteGasMeter()
		ctx := env.vmk.MakeGnoTransactionStore(env.ctx.WithGasMeter(gm))
		res, err := env.vmk.Call(ctx, NewMsgCall(addr, nil, path, fn, nil))
		if err == nil {
			env.vmk.CommitGnoTransactionStore(ctx)
		}
		return res, err
	}

	const r10 = "gno.land/r/full/r10"
	require.NoError(t, deploy(r10, gnolang.GenGnoModV3(r10), `package r10

import (
	"bufio"
	"bytes"
	"crypto/bech32"
	"crypto/chacha20"
	"crypto/cipher"
	"encoding"
	"encoding/base64"
	"encoding/csv"
	"encoding/hex"
	"hash"
	"hash/adler32"
	"io"
	"math/rand"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
)

// Compile-time interface satisfaction checks across 0.10 stdlibs.
var (
	_ encoding.BinaryMarshaler       = (*rand.PCG)(nil)
	_ mut encoding.BinaryUnmarshaler = (mut *rand.PCG)(nil)
	_ encoding.BinaryMarshaler       = time.Time{}
	_ mut encoding.BinaryUnmarshaler = (mut *time.Time)(nil)
	_ encoding.TextMarshaler         = time.Time{}
	_ mut encoding.TextUnmarshaler   = (mut *time.Time)(nil)
	_ encoding.BinaryMarshaler       = (*url.URL)(nil)
	_ mut encoding.BinaryUnmarshaler = (mut *url.URL)(nil)
	_ mut io.ReadWriter              = (mut *bytes.Buffer)(nil)
	_ mut io.Writer                  = (mut *strings.Builder)(nil)
	_ mut io.StringWriter            = (mut *strings.Builder)(nil)
	_ mut hash.Hash32                = adler32.New()
)

var StoredBuf = bytes.NewBufferString("secret")
var StoredDst = make([]byte, 16)

func CheckPCGMarshal(cur realm) bool {
	p := rand.NewPCG(1, 2)
	var bm encoding.BinaryMarshaler = p
	data, err := bm.MarshalBinary()
	if err != nil {
		panic(err)
	}
	q := rand.NewPCG(0, 0)
	var bu mut encoding.BinaryUnmarshaler = q
	if err := bu.UnmarshalBinary(data); err != nil {
		panic(err)
	}
	return p.Uint64() == q.Uint64()
}

func CheckBufferNextCap(cur realm) string {
	b := bytes.NewBufferString("abcdef")
	head := b.Next(2)
	_ = append(head, 'X', 'Y')
	return b.String()
}

func CheckBufioReadSliceCap(cur realm) string {
	r := bufio.NewReader(strings.NewReader("ab\ncd\n"))
	line, err := r.ReadSlice('\n')
	if err != nil {
		panic(err)
	}
	_ = append(line, 'X', 'Y')
	line2, err := r.ReadSlice('\n')
	if err != nil {
		panic(err)
	}
	return string(line2)
}

func CheckParseQueryAndCSV(cur realm) string {
	q, err := url.ParseQuery("k=1&b=x&k=2&k=3")
	if err != nil {
		panic(err)
	}
	rows, err := csv.NewReader(strings.NewReader("a,b\nc,d\n")).ReadAll()
	if err != nil {
		panic(err)
	}
	rows[0][0] = "Z"
	return strings.Join(q["k"], ",") + ":" + rows[0][0] + rows[1][1]
}

func CheckCryptoAndHex(cur realm) string {
	key := make([]byte, 32)
	nonce := make([]byte, 12)
	var s mut cipher.Stream
	var err error
	s, err = chacha20.NewCipher(nonce, key)
	if err != nil {
		panic(err)
	}
	out := make([]byte, 4)
	s.XORKeyStream(out, []byte("abcd"))
	enc := make([]byte, hex.EncodedLen(len(out)))
	hex.Encode(enc, out)
	b64 := make([]byte, base64.StdEncoding.EncodedLen(len(out)))
	base64.StdEncoding.Encode(b64, out)
	if len(enc) != 8 || len(b64) == 0 {
		panic("bad encoding")
	}
	parts := regexp.MustCompile(",").Split("b,a,c", -1)
	sort.Strings(parts)
	encoded, err := bech32.EncodeFromBase256("g", []byte{1, 2, 3})
	if err != nil {
		panic(err)
	}
	_, dec, err := bech32.DecodeToBase256(encoded)
	if err != nil {
		panic(err)
	}
	dec[0] ^= 1
	u := utf16.Encode([]rune("hi"))
	u[0] = 'H'
	return strings.Join(parts, "") + ":" + string(utf16.Decode(u))
}
`))

	for _, c := range []struct{ fn, want string }{
		{"CheckPCGMarshal", "(true bool)"},
		{"CheckBufferNextCap", `("cdef" string)`},
		{"CheckBufioReadSliceCap", `("cd\n" string)`},
		{"CheckParseQueryAndCSV", `("1,2,3:Zd" string)`},
		{"CheckCryptoAndHex", `("abc:Hi" string)`},
	} {
		res, err := call(r10, c.fn)
		if assert.NoError(t, err, c.fn) {
			assert.Contains(t, res, c.want, c.fn)
		}
	}

	// Verify 0.9 callers appending to Reader.Peek, Reader.ReadLine (including
	// '\r' straddling buffer end), and Scanner.Bytes cannot overwrite unread
	// buffer bytes, and Scanner.Bytes() before Scan() remains nil.
	const r09cap = "gno.land/r/full/r09cap"
	require.NoError(t, deploy(r09cap, gnolang.GenGnoModLatest(r09cap), `package r09cap

import (
	"bufio"
	"strings"
)

func CheckPeekCap(cur realm) string {
	r := bufio.NewReader(strings.NewReader("abcdef"))
	p, err := r.Peek(2)
	if err != nil {
		panic(err)
	}
	_ = append(p, 'X', 'Y')
	rest, err := r.ReadString('f')
	if err != nil {
		panic(err)
	}
	return rest
}

func CheckReadLineCap(cur realm) string {
	// 15 'a's + '\r' fills the 16-byte buffer, so ReadLine puts '\r' back.
	r := bufio.NewReaderSize(strings.NewReader("aaaaaaaaaaaaaaa\r\nbb\n"), 16)
	line, isPrefix, err := r.ReadLine()
	if err != nil || !isPrefix {
		panic("expected prefix")
	}
	first := string(line)
	_ = append(line, 'X')
	line2, isPrefix2, err := r.ReadLine()
	if err != nil || isPrefix2 {
		panic("expected rest of line 1")
	}
	second := string(line2)
	line3, _, err := r.ReadLine()
	if err != nil {
		panic(err)
	}
	return first + "|" + second + "|" + string(line3)
}

func CheckScannerCap(cur realm) string {
	sc := bufio.NewScanner(strings.NewReader("ab\ncd\n"))
	if sc.Bytes() != nil {
		panic("expected nil before Scan")
	}
	if !sc.Scan() {
		panic("scan 1")
	}
	tok := sc.Bytes()
	_ = append(tok, 'X', 'Y')
	if !sc.Scan() {
		panic("scan 2")
	}
	return sc.Text()
}
`))
	for _, c := range []struct{ fn, want string }{
		{"CheckPeekCap", `("abcdef" string)`},
		{"CheckReadLineCap", `("aaaaaaaaaaaaaaa||bb" string)`},
		{"CheckScannerCap", `("cd" string)`},
	} {
		res, err := call(r09cap, c.fn)
		if assert.NoError(t, err, c.fn) {
			assert.Contains(t, res, c.want, c.fn)
		}
	}

	// Cross-realm 0.10 static refusal on foreign stdlib buffers & slices,
	// plus verifying Buffer.Bytes() is read-only in 0.10 (cannot append).
	for i, c := range []struct{ name, body, wantErr string }{
		{"foreign bytes.Buffer Write", `import "gno.land/r/full/r10"
func F(cur realm) { r10.StoredBuf.WriteString("x") }`, "read-only"},
		{"foreign slice to hex.Encode", `import ("encoding/hex"; "gno.land/r/full/r10")
func F(cur realm) { hex.Encode(r10.StoredDst, []byte("ab")) }`, "read-only"},
		{"foreign slice to base64.Encode", `import ("encoding/base64"; "gno.land/r/full/r10")
func F(cur realm) { base64.StdEncoding.Encode(r10.StoredDst, []byte("ab")) }`, "read-only"},
		{"0.10 cannot append to Buffer.Bytes", `import "bytes"
func F(cur realm) { b := bytes.NewBufferString("hi"); _ = append(b.Bytes(), 'X') }`, "read-only"},
	} {
		name := "fbad" + string(rune('a'+i))
		path := "gno.land/r/full/" + name
		err := deploy(path, gnolang.GenGnoModV3(path), "package "+name+"\n\n"+c.body+"\n")
		if assert.Error(t, err, c.name) {
			assert.Contains(t, err.Error(), c.wantErr, c.name)
		}
	}

	// R20 regression: hash.Hash/Hash32/Hash64, crypto/cipher.AEAD, and
	// encoding/binary.AppendByteOrder must all work as plain interfaces
	// (including in exported realm signatures and read-only calls), while
	// concrete binary.BigEndian.AppendUint16 still returns mut []byte.
	const r10plain = "gno.land/r/full/r10plain"
	require.NoError(t, deploy(r10plain, gnolang.GenGnoModV3(r10plain), `package r10plain

import (
	"crypto/cipher"
	"encoding/binary"
	"hash"
	"hash/adler32"
)

var hGlobal mut hash.Hash32 = adler32.New()
var boGlobal binary.AppendByteOrder = binary.BigEndian

func AcceptHash(h hash.Hash) int              { return h.Size() }
func AcceptHash32(h hash.Hash32) uint32       { return h.Sum32() }
func AcceptHash64(h hash.Hash64) uint64       { return h.Sum64() }
func AcceptAEAD(a cipher.AEAD) int            { return a.NonceSize() }
func AcceptAppendBO(b binary.AppendByteOrder) []byte { return b.AppendUint16(nil, 0x0102) }

func ReadGlobalHash() int { return len(hGlobal.Sum(nil)) }
func ReadGlobalBO() int   { return len(boGlobal.AppendUint16(nil, 42)) }

func CheckConcreteAppendMut(cur realm) int {
	b := binary.BigEndian.AppendUint16(nil, 0x0102)
	b = binary.BigEndian.AppendUint32(b, 0x03040506)
	b[0] = 9
	return len(b) + int(b[0]) + ReadGlobalHash() + ReadGlobalBO() + AcceptHash(adler32.New()) + len(AcceptAppendBO(binary.LittleEndian))
}
`))
	resPlain, errPlain := call(r10plain, "CheckConcreteAppendMut")
	require.NoError(t, errPlain)
	assert.Contains(t, resPlain, "(27 int)")
}

// TestVMKeeperStdlibV10NativeEffectsAndRestart pins the behavior of effectful
// native stdlib boundaries and global stdlib state under gno 0.10:
//   - sys/params setters reject read-only / non-crossing code via WritesNoState,
//     matching chain/params.
//   - math/rand global state (Rule (c) package-global mutation) stays
//     deterministic across warm execution vs cold VMKeeper restart.
//   - chain.Emit is currently permitted from both crossing and non-crossing
//     (read-only) calls; pinned explicitly so any future restriction is conscious.
func TestVMKeeperStdlibV10NativeEffectsAndRestart(t *testing.T) {
	// 1. sys/params WritesNoState enforcement + chain.Emit RO pin.
	t.Run("sys_params_writes_no_state_and_chain_emit", func(t *testing.T) {
		env := setupTestEnv()
		addr := crypto.AddressFromPreimage([]byte("addr-native"))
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
		call := func(path, fn string) (string, error) {
			gm := types.NewInfiniteGasMeter()
			ctx := env.vmk.MakeGnoTransactionStore(env.ctx.WithGasMeter(gm))
			res, err := env.vmk.Call(ctx, NewMsgCall(addr, nil, path, fn, nil))
			if err == nil {
				env.vmk.CommitGnoTransactionStore(ctx)
			}
			return res, err
		}

		// sys/params restricts callers to gno.land/r/sys/params.
		const sysParamsPath = "gno.land/r/sys/params"
		require.NoError(t, deploy(sysParamsPath, gnolang.GenGnoModV3(sysParamsPath), `package params

import (
	"chain"
	prms "sys/params"
)

func SetCrossing(cur realm) string {
	prms.SetSysParamString("vm", "p", "sysnames_pkgpath", "gno.land/r/sys/users")
	v, _ := prms.GetSysParamString("vm", "p", "sysnames_pkgpath")
	return v
}

func setRO() {
	prms.SetSysParamString("vm", "p", "sysnames_pkgpath", "gno.land/r/pwn/one")
}

func TrySetNonCrossing(cur realm) {
	setRO()
}

var storedRO func()

func TrySetStoredROFuncVal(cur realm) {
	storedRO = func() { prms.SetSysParamString("vm", "p", "sysnames_pkgpath", "gno.land/r/pwn/two") }
	storedRO()
}

func GetRO() func() {
	return func() { prms.SetSysParamString("vm", "p", "sysnames_pkgpath", "gno.land/r/pwn/three") }
}

func GetVal() string {
	v, _ := prms.GetSysParamString("vm", "p", "sysnames_pkgpath")
	return v
}

func EmitRO() string {
	chain.Emit("ping", "k", "ro")
	return "emitted"
}

func EmitCrossing(cur realm) string {
	chain.Emit("ping", "k", "cross")
	return EmitRO()
}
`))

		res, err := call(sysParamsPath, "SetCrossing")
		require.NoError(t, err)
		assert.Contains(t, res, `("gno.land/r/sys/users" string)`)

		// Non-crossing helper inside r/sys/params runs with WritesNoState() == true.
		_, err = call(sysParamsPath, "TrySetNonCrossing")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "read-only code cannot set a sys param")

		// Escaped read-only func value stored in a var runs with WritesNoState() == true.
		_, err = call(sysParamsPath, "TrySetStoredROFuncVal")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "read-only code cannot set a sys param")

		// Foreign realm invoking a returned plain func() from r/sys/params also runs RO.
		const evilPath = "gno.land/r/native/evilparams"
		require.NoError(t, deploy(evilPath, gnolang.GenGnoModV3(evilPath), `package evilparams

import "gno.land/r/sys/params"

func Attack(cur realm) {
	params.GetRO()()
}
`))
		_, err = call(evilPath, "Attack")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "read-only code cannot set a sys param")

		// Param value must remain untouched.
		got, err := env.vmk.QueryEval(env.ctx, sysParamsPath, "GetVal()")
		require.NoError(t, err)
		assert.Contains(t, got, `("gno.land/r/sys/users" string)`)

		// Pin current chain.Emit behavior: permitted in both crossing and RO calls.
		resEmit, err := call(sysParamsPath, "EmitCrossing")
		require.NoError(t, err)
		assert.Contains(t, resEmit, `("emitted" string)`)

		gotEmitRO, err := env.vmk.QueryEval(env.ctx, sysParamsPath, "EmitRO()")
		require.NoError(t, err)
		assert.Contains(t, gotEmitRO, `("emitted" string)`)
	})

	// 2. math/rand top-level state determinism across warm vs cold VMKeeper restart.
	t.Run("math_rand_warm_vs_cold_restart", func(t *testing.T) {
		runSeq := func(restartBeforeThird bool) [3]string {
			env := setupTestEnv()
			addr := crypto.AddressFromPreimage([]byte("addr-rand"))
			{
				ctx := env.vmk.MakeGnoTransactionStore(env.ctx)
				env.acck.SetAccount(ctx, env.acck.NewAccountWithAddress(ctx, addr))
				env.bankk.SetCoins(ctx, addr, initialBalance)
				env.vmk.CommitGnoTransactionStore(ctx)
			}
			const rPath = "gno.land/r/native/randchk"
			ctx := env.vmk.MakeGnoTransactionStore(env.ctx)
			require.NoError(t, env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, rPath, []*std.MemFile{
				{Name: "gnomod.toml", Body: gnolang.GenGnoModV3(rPath)},
				{Name: "z.gno", Body: `package randchk

import "math/rand"

var Last uint64

func Draw(cur realm) uint64 {
	Last = rand.Uint64()
	return Last
}
`},
			})))
			env.vmk.CommitGnoTransactionStore(ctx)

			vmk := env.vmk
			var out [3]string
			for i := range 3 {
				if i == 2 && restartBeforeThird {
					vmk2 := NewVMKeeper(env.vmk.baseKey, env.vmk.iavlKey, env.acck, env.bankk, env.prmk)
					vmk2.Initialize(log.NewNoopLogger(), env.ctx.MultiStore())
					vmk = vmk2
				}
				gm := types.NewInfiniteGasMeter()
				txCtx := vmk.MakeGnoTransactionStore(env.ctx.WithGasMeter(gm))
				res, err := vmk.Call(txCtx, NewMsgCall(addr, nil, rPath, "Draw", nil))
				require.NoError(t, err)
				vmk.CommitGnoTransactionStore(txCtx)
				out[i] = res
			}
			return out
		}

		warm := runSeq(false)
		cold := runSeq(true)
		t.Logf("math/rand warm=%v cold=%v", warm, cold)
		require.Equal(t, warm, cold, "warm and cold-restarted nodes must agree on math/rand output")
	})
}

package vm

import (
	"strings"
	"testing"

	"github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/std"
)

const r3f1Lib = "package ifc\n\ntype Box struct{ V int }\n\ntype Holder struct{ B mut *Box }\n"

const r3f1Dep = "package dep\n\nimport \"gno.land/p/test/ifc\"\n\nvar h = &ifc.Holder{B: &ifc.Box{}}\n\nfunc bump(x mut *ifc.Holder) { x.B.V = 4 }\n\nfunc Set(cur realm) { bump(h) }\n\nfunc Get() int { return h.B.V }\n"

func r3f1Files(path, name, body string) []*std.MemFile {
	fs := []*std.MemFile{{Name: "gnomod.toml", Body: gnolang.GenGnoModV3(path)}, {Name: name, Body: body}}
	if name < "gnomod.toml" {
		fs[0], fs[1] = fs[1], fs[0]
	}
	return fs
}

// A /p/ package with a mut mark inside an exported type, and a realm that
// writes through it: one transaction or two must give the same answer, and a
// restarted node must accept what deploy accepted.
func TestMutFieldDeployAndBootAgree(t *testing.T) {
	const lib, dep = "gno.land/p/test/ifc", "gno.land/r/test/dep"
	accepted := map[bool]bool{}
	for _, oneTx := range []bool{true, false} {
		env := setupTestEnv()
		ctx := env.vmk.MakeGnoTransactionStore(env.ctx)
		addr := crypto.AddressFromPreimage([]byte("addr1"))
		env.acck.SetAccount(ctx, env.acck.NewAccountWithAddress(ctx, addr))
		env.bankk.SetCoins(ctx, addr, initialBalance)
		if err := env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, lib, r3f1Files(lib, "ifc.gno", r3f1Lib))); err != nil {
			t.Fatalf("oneTx=%v: lib: %v", oneTx, err)
		}
		if !oneTx {
			env.vmk.CommitGnoTransactionStore(ctx)
			ctx = env.vmk.MakeGnoTransactionStore(env.ctx)
		}
		err := env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, dep, r3f1Files(dep, "dep.gno", r3f1Dep)))
		accepted[oneTx] = err == nil
		if !accepted[oneTx] {
			t.Fatalf("oneTx=%v: expected deploy accepted, got err: %v", oneTx, err)
		}
		if _, err := env.vmk.Call(ctx, NewMsgCall(addr, nil, dep, "Set", nil)); err != nil {
			t.Fatalf("oneTx=%v: Set: %v", oneTx, err)
		}
		env.vmk.CommitGnoTransactionStore(ctx) // queries read committed state
		ctx = env.vmk.MakeGnoTransactionStore(env.ctx)
		if res, err := env.vmk.QueryEval(ctx, dep, "Get()"); !strings.Contains(res, "(4 int)") {
			t.Fatalf("oneTx=%v: Get() = %q, %v", oneTx, res, err)
		}
		if boot := restartBootPreprocess(env, ctx); boot != nil {
			t.Fatalf("oneTx=%v: deploy accepted=%v, but the restarted node panics: %v", oneTx, err == nil, boot)
		}
	}
	if accepted[true] != accepted[false] {
		t.Fatalf("one transaction accepted=%v, two transactions accepted=%v", accepted[true], accepted[false])
	}
}

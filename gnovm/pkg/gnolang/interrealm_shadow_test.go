package gnolang

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestInterrealmV3ShadowOracle is the Shadow-Assert differential oracle
// specified in ADR §8 Commit 4:
//
// It generates a seeded corpus of multi-realm + /p/ Gno programs exercising
// every write form (struct field, pointer deref, slice index, map index,
// append, copy, delete, fresh local, crossing call, /p/ mutator, scoped func
// callback, and mut method value), checks every package with Interrealm v3's
// static checker, and executes every statically-accepted program inside GnoVM
// while PR #6495's runtime ownership & write-barrier checks are active.
//
// Soundness invariant: 0 Bucket A runtime write-model panics on any program
// accepted by Interrealm v3.
func TestInterrealmV3ShadowOracle(t *testing.T) {
	const numSeeds = 60

	bucketARefusals := []string{
		refuseLibWrite,
		refuseByValue,
		refuseUncrossed,
		refuseTainted,
		refuseAppend,
		refuseCopy,
		refuseDelete,
	}

	accepted := 0
	rejected := 0
	totalWrites := 0

	for seed := int64(1); seed <= numSeeds; seed++ {
		rng := rand.New(rand.NewSource(seed))
		injectBug := rng.Intn(3) == 0 // 1/3 of programs inject a static violation

		pkgs, expectedWrites := genV3ShadowProgram(rng, seed, injectBug)
		store := wgNewStore()

		var deployErr string
		for _, mp := range pkgs {
			if err := wgDeploy(store, mp); err != "" {
				deployErr = err
				break
			}
		}

		if injectBug {
			require.NotEmpty(t, deployErr, "seed %d: buggy program must be rejected statically by Interrealm v3", seed)
			rejected++
			continue
		}

		require.Empty(t, deployErr, "seed %d: valid Interrealm v3 program failed deploy: %s", seed, deployErr)
		accepted++

		// Execute Entry() in realm A under PR #6495's active runtime checks.
		m := NewMachineWithOptions(MachineOptions{
			PkgPath: fmt.Sprintf("gno.land/r/s%d/ra", seed),
			Store:   store,
		})
		var runPanic string
		func() {
			defer m.Release()
			defer func() {
				if r := recover(); r != nil {
					runPanic = fmt.Sprint(r)
				}
			}()
			x := Call(X("Entry"))
			m.MaybeInjectCurForEval(x)
			res := m.Eval(x)
			if len(res) != 1 || res[0].GetInt() != int64(expectedWrites) {
				runPanic = fmt.Sprintf("unexpected write count: got %v want %d", res, expectedWrites)
			}
		}()

		for _, ref := range bucketARefusals {
			assert.False(t, strings.Contains(runPanic, ref),
				"seed %d: SOUNDNESS FAILURE — Bucket A runtime panic %q escaped Interrealm v3 static check: %s",
				seed, ref, runPanic)
		}
		require.Empty(t, runPanic, "seed %d: unexpected runtime panic on statically-accepted program: %s", seed, runPanic)
		totalWrites += expectedWrites
	}

	t.Logf("Shadow Oracle: %d seeds (%d accepted & executed cleanly, %d buggy statically rejected, %d verified writes, 0 Bucket A runtime panics)",
		numSeeds, accepted, rejected, totalWrites)
	assert.Greater(t, accepted, 20)
	assert.Greater(t, rejected, 10)
}

func genV3ShadowProgram(rng *rand.Rand, seed int64, injectBug bool) ([]*std.MemPackage, int) {
	pPath := fmt.Sprintf("gno.land/p/s%d/lib", seed)
	bPath := fmt.Sprintf("gno.land/r/s%d/rb", seed)
	aPath := fmt.Sprintf("gno.land/r/s%d/ra", seed)

	libBody := `package lib

type Data struct {
	N int
	S mut []int
	M mut map[string]int
}

func NewData() mut *Data {
	return &Data{
		N: 0,
		S: []int{1, 2, 3},
		M: map[string]int{"k": 1},
	}
}

func (d mut *Data) Bump(v int) {
	d.N += v
}

func MutateAll(d mut *Data, cb scoped func(int)) {
	d.N++
	d.S[0] = d.N
	d.S = append(d.S, d.N)
	tmp := make([]int, 1)
	copy(tmp, d.S)
	d.M["k"] = d.N
	delete(d.M, "z")
	cb(1)
}

func ReadOnly(d *Data) int {
	return d.N + len(d.S) + len(d.M)
}
`

	rbBody := fmt.Sprintf(`package rb

import "%s"

var bData = lib.NewData()

func CrossUpdate(cur realm, d *lib.Data) int {
	// Read foreign d, mutate own bData.
	v := lib.ReadOnly(d)
	bData.N += v
	return bData.N
}

func ReadB() *lib.Data {
	return bData
}
`, pPath)

	var raLines []string
	raLines = append(raLines,
		"package ra",
		fmt.Sprintf("import (\n\t%q\n\t%q\n)", pPath, bPath),
		"var aData = lib.NewData()",
		"var aCount int",
	)

	writes := 0
	if injectBug {
		// Randomly choose one of 6 distinct static violation families.
		switch rng.Intn(6) {
		case 0:
			// Non-crossing realm func mutates package global.
			raLines = append(raLines, "func Bad() { aCount++ }")
		case 1:
			// Crossing realm func tries to mutate foreign realm's returned pointer.
			raLines = append(raLines, "func Bad(cur realm) { rb.ReadB().N = 99 }")
		case 2:
			// Passing read-only foreign pointer to /p/ mutator.
			raLines = append(raLines, "func Bad(cur realm) { lib.MutateAll(rb.ReadB(), func(int) {}) }")
		case 3:
			// Escaping mutating method value.
			raLines = append(raLines, "func Bad(cur realm) func(int) { return aData.Bump }")
		case 4:
			// Escaping cur realm via closure.
			raLines = append(raLines, "func Bad(cur realm) func() { return func() { _ = cur } }")
		case 5:
			// Law B1: exported realm function taking mut parameter.
			raLines = append(raLines, "func Bad(cur realm, d mut *lib.Data) { d.N++ }")
		}
		raLines = append(raLines, "func Entry(cur realm) int { return 0 }")
	} else {
		var body []string
		body = append(body, "writes := 0")
		steps := 3 + rng.Intn(5)
		for range steps {
			switch rng.Intn(6) {
			case 0:
				// Direct field / global mutation in RW.
				body = append(body, "aCount++", "aData.N++", "writes++")
				writes++
			case 1:
				// /p/ mutator + scoped callback mutating outer local & global.
				body = append(body,
					"lib.MutateAll(aData, func(d int) { aCount += d; writes += d })",
				)
				writes++
			case 2:
				// Fresh local object mutated inside RO helper!
				body = append(body, "writes += freshROHelper()")
				writes++
			case 3:
				// Scoped callback calling mutating method on own realm's global Data.
				body = append(body,
					"lib.MutateAll(aData, func(d int) { aData.Bump(d) })",
					"writes++",
				)
				writes++
			case 4:
				// Crossing call to realm B passing read-only aData.
				body = append(body,
					"_ = rb.CrossUpdate(cross(cur), aData)",
					"writes++",
				)
				writes++
			case 5:
				// Slice & map mutations on own global Data.
				body = append(body,
					"aData.S[0] = aCount",
					"aData.M[\"x\"] = aCount",
					"writes++",
				)
				writes++
			}
		}
		body = append(body, "return writes")

		raLines = append(raLines,
			`func freshROHelper() int {
	local := lib.NewData()
	local.N = 7
	local.S[0] = 9
	local.M["a"] = 1
	return 1
}`,
			"func Entry(cur realm) int {\n\t"+strings.Join(body, "\n\t")+"\n}",
		)
	}

	pkgs := []*std.MemPackage{
		{Type: MPUserProd, Name: "lib", Path: pPath, Files: []*std.MemFile{{Name: "gnomod.toml", Body: GenGnoModV3(pPath)}, {Name: "lib.gno", Body: libBody}}},
		{Type: MPUserProd, Name: "rb", Path: bPath, Files: []*std.MemFile{{Name: "gnomod.toml", Body: GenGnoModV3(bPath)}, {Name: "rb.gno", Body: rbBody}}},
		{Type: MPUserProd, Name: "ra", Path: aPath, Files: []*std.MemFile{{Name: "gnomod.toml", Body: GenGnoModV3(aPath)}, {Name: "ra.gno", Body: strings.Join(raLines, "\n")}}},
	}
	return pkgs, writes
}

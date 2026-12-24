package doc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnolang/gno/gnovm/pkg/gnofmt"
	"github.com/gnolang/gno/gnovm/pkg/gnolang"
	gnoparser "github.com/gnolang/gno/gnovm/pkg/parser"
	"github.com/stretchr/testify/require"
)

// TestV3ToolingFrontendsFuzz systematically fuzzes random gno 0.9 (using `mut`
// and `scoped` as ordinary identifiers) and gno 0.10 (combining mut, scoped,
// mut func, mut variadic, per-method mut interfaces, embedded interfaces, and
// inline comments) packages across gnoparser, gnofmt (idempotence + zero wrap
// leaks), and gno doc (JSON + text, zero wrap leaks, exported method visibility).
func TestV3ToolingFrontendsFuzz(t *testing.T) {
	rng := rand.New(rand.NewSource(20261224))
	proc := gnofmt.NewProcessor(nil)

	// Part 1: 60 random gno 0.9 packages using `mut` and `scoped` as identifiers.
	for i := range 60 {
		src := genRandom09Pkg(rng, i)
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "gnomod.toml"), fmt.Appendf(nil, "module = \"gno.land/p/fuzz/legacy%d\"\ngno = \"0.9\"\n", i), 0o644))
		fpath := filepath.Join(dir, "p.gno")
		require.NoError(t, os.WriteFile(fpath, []byte(src), 0o644))

		// 1) gnofmt must succeed, be idempotent, and never leak wrap markers.
		fmt1, err := proc.FormatFile(fpath)
		require.NoError(t, err, "0.9 case %d gnofmt failed:\n%s", i, src)
		require.NotContains(t, string(fmt1), "ᵍ", "0.9 case %d leaked wrap marker", i)
		require.NoError(t, os.WriteFile(fpath, fmt1, 0o644))
		fmt2, err := proc.FormatFile(fpath)
		require.NoError(t, err, "0.9 case %d gnofmt pass 2 failed", i)
		require.Equal(t, string(fmt1), string(fmt2), "0.9 case %d gnofmt not idempotent", i)

		// 2) gno doc (JSON + text) must succeed without wrap marker leaks.
		mpkg, err := gnolang.ReadMemPackage(dir, fmt.Sprintf("gno.land/p/fuzz/legacy%d", i), gnolang.MPAnyAll)
		require.NoError(t, err)
		d, err := NewDocumentableFromMemPkg(mpkg, false, "", "")
		require.NoError(t, err, "0.9 case %d NewDocumentableFromMemPkg failed:\n%s", i, string(fmt1))
		jdoc, err := d.WriteJSONDocumentation(nil)
		require.NoError(t, err, "0.9 case %d WriteJSONDocumentation failed", i)
		jb, err := json.Marshal(jdoc)
		require.NoError(t, err)
		require.NotContains(t, string(jb), "ᵍ", "0.9 case %d JSON leaked wrap marker", i)

		var out bytes.Buffer
		require.NoError(t, d.WriteDocumentation(&out, &WriteDocumentationOptions{ShowAll: true}))
		require.NotContains(t, out.String(), "ᵍ", "0.9 case %d text doc leaked wrap marker", i)
	}

	// Part 2: 120 random gno 0.10 packages combining qualifiers, comments, and per-method mut interfaces.
	for i := range 120 {
		src, expectedExportedIfaceMethods := genRandom010Pkg(rng, i)
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "gnomod.toml"), fmt.Appendf(nil, "module = \"gno.land/p/fuzz/v10_%d\"\ngno = \"0.10\"\n", i), 0o644))
		fpath := filepath.Join(dir, "p.gno")
		require.NoError(t, os.WriteFile(fpath, []byte(src), 0o644))

		// 1) ScanTypeQualifiers must succeed without mutating comments.
		stripped, _ := gnoparser.ScanTypeQualifiers([]byte(src))
		require.Len(t, stripped, len(src), "0.10 case %d ScanTypeQualifiers changed byte length", i)

		// 2) gnofmt must succeed, be idempotent, and never leak wrap markers.
		fmt1, err := proc.FormatFile(fpath)
		require.NoError(t, err, "0.10 case %d gnofmt failed:\n%s", i, src)
		require.NotContains(t, string(fmt1), "ᵍ", "0.10 case %d leaked wrap marker:\n%s", i, string(fmt1))
		require.NoError(t, os.WriteFile(fpath, fmt1, 0o644))
		fmt2, err := proc.FormatFile(fpath)
		require.NoError(t, err, "0.10 case %d gnofmt pass 2 failed:\n%s", i, string(fmt1))
		require.Equal(t, string(fmt1), string(fmt2), "0.10 case %d gnofmt not idempotent:\n---1---\n%s\n---2---\n%s", i, string(fmt1), string(fmt2))

		// 3) gno doc (JSON + text: both ShowAll=true and ShowAll=false + symbol lookup W, W.WriteMut, S)
		mpkg, err := gnolang.ReadMemPackage(dir, fmt.Sprintf("gno.land/p/fuzz/v10_%d", i), gnolang.MPAnyAll)
		require.NoError(t, err)
		for _, sym := range [][2]string{{"", ""}, {"W", ""}, {"W", "WriteMut"}, {"S", ""}} {
			d, err := NewDocumentableFromMemPkg(mpkg, false, sym[0], sym[1])
			require.NoError(t, err, "0.10 case %d sym=%v NewDocumentableFromMemPkg failed:\n%s", i, sym, string(fmt1))
			jdoc, err := d.WriteJSONDocumentation(nil)
			require.NoError(t, err, "0.10 case %d sym=%v WriteJSONDocumentation failed:\n%s", i, sym, string(fmt1))
			jb, err := json.Marshal(jdoc)
			require.NoError(t, err)
			require.NotContains(t, string(jb), "ᵍ", "0.10 case %d sym=%v JSON leaked wrap marker:\n%s", i, sym, string(jb))

			for _, typ := range jdoc.Types {
				for _, elem := range typ.InterElems {
					if elem.Method != nil {
						require.False(t, strings.HasPrefix(elem.Method.Name, "ᵍ"), "case %d leaked wrapped method name %q", i, elem.Method.Name)
						require.False(t, strings.HasPrefix(elem.Method.Name, "mut "), "case %d leaked mut prefix in Name %q", i, elem.Method.Name)
					}
				}
			}

			for _, showAll := range []bool{false, true} {
				var out bytes.Buffer
				require.NoError(t, d.WriteDocumentation(&out, &WriteDocumentationOptions{ShowAll: showAll}),
					"0.10 case %d sym=%v showAll=%v failed:\n%s", i, sym, showAll, string(fmt1))
				txt := out.String()
				require.NotContains(t, txt, "ᵍ", "0.10 case %d sym=%v showAll=%v text doc leaked wrap marker:\n%s", i, sym, showAll, txt)
				if sym[0] == "W" && sym[1] == "" {
					for _, mname := range expectedExportedIfaceMethods {
						if mname == "Close" {
							continue
						}
						require.Contains(t, txt, mname, "0.10 case %d W doc dropped exported method %q:\n%s", i, mname, txt)
					}
					require.NotContains(t, txt, "Has unexported methods", "0.10 case %d falsely flagged W exported mut methods as unexported:\n%s", i, txt)
				}
			}
		}
	}
}

func genRandom09Pkg(r *rand.Rand, id int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "package p%d\n\n", id)
	b.WriteString("type mut struct { scoped int; mut string }\n")
	b.WriteString("type Box struct { mut int; scoped func() }\n")
	b.WriteString("func Take(a int, mut string, scoped int) (int, string) {\n")
	if r.Intn(2) == 0 {
		b.WriteString("\tmut := a + scoped\n\treturn mut, \"ok\"\n")
	} else {
		b.WriteString("\tvar scoped = mut\n\treturn a, scoped\n")
	}
	b.WriteString("}\n")
	if r.Intn(2) == 0 {
		b.WriteString("func (m *mut) scoped(mut int) int { return m.scoped + mut }\n")
	}
	if r.Intn(2) == 0 {
		b.WriteString("type I interface { Mut(mut string) int; Scoped(scoped func()) }\n")
	}
	return b.String()
}

func genRandom010Pkg(r *rand.Rand, id int) (string, []string) {
	var b strings.Builder
	var exportedMethods []string
	fmt.Fprintf(&b, "package p%d\n\n", id)

	// Struct with mixed mut/ro fields
	b.WriteString("// S is a fuzz struct.\ntype S struct {\n")
	fields := []string{
		"\tA int",
		"\tP mut *int",
		"\tRO *int",
		"\tBuf mut []byte",
		"\tM mut map[string]mut *int",
		"\tFn mut func(x mut []byte) int",
		"\tAny mut any",
	}
	for _, f := range fields {
		if r.Intn(3) != 0 {
			b.WriteString(f + "\n")
		}
	}
	b.WriteString("}\n\n")

	// Interface with random combination of RO methods, mut methods, mut data params, scoped callbacks
	b.WriteString("// W is a fuzz interface with exported methods.\ntype W interface {\n")
	if r.Intn(2) == 0 {
		b.WriteString("\t// ReadOnly reads.\n\tReadOnly(p []byte) int\n")
		exportedMethods = append(exportedMethods, "ReadOnly")
	}
	if r.Intn(2) == 0 {
		b.WriteString("\t// WriteMut writes.\n\tmut /* keep */ WriteMut(p []byte) (int, error)\n")
	} else {
		b.WriteString("\t// WriteMut writes.\n\tmut WriteMut(p []byte) (int, error)\n")
	}
	exportedMethods = append(exportedMethods, "WriteMut")
	if r.Intn(2) == 0 {
		b.WriteString("\tFill(dst mut []byte) int\n")
		exportedMethods = append(exportedMethods, "Fill")
	}
	if r.Intn(2) == 0 {
		b.WriteString("\tEach(cb scoped func(k string) bool)\n")
		exportedMethods = append(exportedMethods, "Each")
	}
	if r.Intn(2) == 0 {
		b.WriteString("\tmut Swap(i, j int)\n")
		exportedMethods = append(exportedMethods, "Swap")
	}
	b.WriteString("}\n\n")

	// Interface with mixed exported + unexported mut methods (tests trimUnexportedMethods else-branch!)
	if r.Intn(2) == 0 {
		b.WriteString("// MixedW has both exported and unexported mut methods.\ntype MixedW interface {\n\tmut Open(p []byte) int\n\tmut secret() int\n}\n\n")
	}

	// Embedded interface
	if r.Intn(2) == 0 {
		b.WriteString("// W2 embeds W.\ntype W2 interface {\n\tW\n\tmut Close() error\n}\n\n")
		exportedMethods = append(exportedMethods, "Close")
	}

	// Functions with variadic mut, comments, scoped callbacks, mut func, type switches
	comment := ""
	if r.Intn(2) == 0 {
		comment = "/* keep */ "
	}
	fmt.Fprintf(&b, "// Join combines writers.\nfunc Join(ws mut %s...mut W) mut W { return ws[0] }\n\n", comment)
	fmt.Fprintf(&b, "// Apply runs a lent callback.\nfunc Apply(xs mut %s[]int, cb scoped func(int)) {\n\tfor _, x := range xs {\n\t\tcb(x)\n\t}\n}\n\n", comment)
	b.WriteString("// Counter returns a mut func.\nfunc Counter() mut func() int {\n\tn := 0\n\treturn func() int { n++; return n }\n}\n\n")

	if r.Intn(2) == 0 {
		b.WriteString("// Inspect uses type switch on mut any.\nfunc Inspect(a mut any) int {\n\tswitch v := a.(type) {\n\tcase mut *S:\n\t\t_ = v\n\t\treturn 1\n\tcase mut W:\n\t\t_ = v\n\t\treturn 2\n\t}\n\treturn 0\n}\n\n")
	}

	b.WriteString("// Bump mutates receiver.\nfunc (s mut *S) Bump(xs mut []int) { xs[0]++ }\n")
	return b.String(), exportedMethods
}

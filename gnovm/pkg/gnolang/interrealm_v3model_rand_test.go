package gnolang_test

// TestV3ModelRandom builds seeded random 0.10 programs: a chain of 1-4 hops
// from atk.Go (a crossing call) to one write, each hop a different way to
// reach code (cross, by name, value, method, interface, literals). The chain
// model below answers it from the ADR; the VM runs it through mxExec.
//
//	GNO_MATRIX=1 GNO_V3RAND_N=500 GNO_V3RAND_SEED=1 go test ./gnovm/pkg/gnolang -run TestV3ModelRandom -count=1

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// ---- the chain model ----------------------------------------------------

// v3Hop is one step of the chain: how code in from reaches code in to.
type v3Hop struct {
	kind     string // cross curcall curhelper name localname value method iface methval methexpr litcall deferlit scopedlit varlend deferlend ownval esclit
	from, to string
}

// v3ChainModel answers a chain ending in write ("gn": vic's GN++, "param":
// params.SetString). It returns the refused package, or run refusal, or the
// realm whose state the write changed.
func v3ChainModel(hops []v3Hop, write string) (deploy string, run bool, lands string, rule string) {
	refused := map[string]string{}
	refuse := func(p, r string) {
		if refused[p] == "" {
			refused[p] = r
		}
	}
	// Static: the body's mode (§6.2, WP §5.1) and whether cur is in reach.
	static, hasCur, curBad := "RW:atk", true, "" // atk.Go is crossing
	mode := "RW:atk"                             // run time (D1)
	for _, h := range hops {
		switch h.kind {
		case "cross", "curcall", "curhelper":
			if curBad != "" {
				refuse(h.from, curBad)
			}
		}
		switch h.kind {
		case "cross": // §5: a crossing call writes as the callee's realm
			static, hasCur, curBad, mode = "RW:"+h.to, true, "", "RW:"+h.to
		case "curcall", "curhelper": // D6 / own crossing function with cur: same realm, same mode
			static, hasCur, curBad = "RW:"+h.to, true, ""
		case "litcall", "ownval": // §6.2.4 fn_scoped: frame mode and Γ (own scoped-only func var preserves mode)
		case "scopedlit", "varlend": // §6.2.4 fn_scoped: frame mode and Γ, but
			if v3Lib(h.to) {
				// D2.8: a library closure taking no mut or scoped reference,
				// entered through a value (EachS's f()), sets no param.
				mode = "RO"
			}
		case "deferlend": // §6.2.4: deferred call lending literal; may not capture cur
			if hasCur && curBad == "" {
				curBad = "§6.2.4 deferred literal captures cur"
			}
			if v3Lib(h.to) {
				mode = "RO"
			}
		case "deferlit": // §6.2.4: a deferred literal may not capture a realm
			if hasCur && curBad == "" {
				curBad = "§6.2.4 deferred literal captures cur"
			}
		case "esclit": // §6.2.4 fn_esc: RO body, captures must be Esc
			static, mode = "RO", "RO"
			if hasCur && curBad == "" {
				curBad = "§6.2.4 fn_esc captures cur"
			}
		default: // a new function body, entered without crossing
			hasCur, curBad = false, ""
			if v3Realm(h.to) {
				// D1: a non-crossing realm function or method without mut
				// parameters is ATTR_V3_READONLY however it is reached.
				static, mode = "RO", "RO"
				break
			}
			static = "Poly"
			// localname (f := lib.H; f()) is reached by name: R2.2, which D2.8 cites.
			switch h.kind {
			case "value", "methval", "iface":
				// D2.8 libByValueRO; §3.1 Option A for a plain interface.
				mode = "RO"
			}
		}
	}
	last := hops[len(hops)-1].to
	switch {
	case write == "gnforeign": // §3.3 last bullet, §6.2.1: another realm's global is ro
		refuse(last, "§3.3 atk writes vic.GN")
	case write == "gn" && static != "RW:vic":
		refuse(last, "§6.2.1 GN written outside RW(vic)")
	}
	for _, p := range []string{"lib", "far", "vic", "atk"} {
		if r := refused[p]; r != "" {
			return p, false, "", r
		}
	}
	if !strings.HasPrefix(mode, "RW:") {
		return "", true, "", "D2.8 a read-only stretch writes nothing"
	}
	return "", false, mode[3:], "write lands as " + mode[3:]
}

// ---- the generator --------------------------------------------------------

type v3Gen struct {
	r     *rand.Rand
	s     *mxScen
	n     int
	hops  []v3Hop
	write string // the write the chain ends in: gn, gnforeign (atk writes vic.GN) or param
}

func (g *v3Gen) pkg(name string) *mxPkg { return g.s.pkg(name) }

// reach: the packages code in p may call (imports point down the deploy order).
var v3Reach = map[string][]string{
	"atk": {"atk", "vic", "lib", "far"},
	"vic": {"vic", "lib", "far"},
	"far": {"far", "lib"},
	"lib": {"lib"},
}

func (g *v3Gen) qual(from, to, sym string) string {
	if from == to {
		return sym
	}
	return to + "." + sym
}

// body returns statements in package p that run the rest of the chain.
func (g *v3Gen) body(p string, hasCur bool, left int, write string) string {
	if left == 0 {
		switch {
		case write == "gn" && p == "vic":
			g.write = "gn"
			return "GN++"
		case write == "gn" && p == "atk":
			g.write = "gnforeign"
			return "vic.GN++"
		}
		g.write = "param"
		return `params.SetString("k", "x")`
	}
	var kinds []string
	if hasCur && v3Realm(p) {
		kinds = append(kinds, "cross", "curcall", "curhelper")
	}
	if v3Realm(p) {
		kinds = append(kinds, "ownval")
	}
	kinds = append(kinds, "name", "localname", "value", "method", "iface", "methval", "methexpr", "litcall", "deferlit", "scopedlit", "varlend", "deferlend", "esclit")
	k := kinds[g.r.Intn(len(kinds))]
	g.n++
	n := g.n
	to := p
	switch k {
	case "cross":
		if p == "atk" && g.r.Intn(2) == 0 {
			to = "vic"
		}
	case "curcall", "curhelper", "litcall", "deferlit", "scopedlit", "varlend", "deferlend", "ownval", "esclit":
	default:
		rs := v3Reach[p]
		to = rs[g.r.Intn(len(rs))]
	}
	g.hops = append(g.hops, v3Hop{k, p, to})
	tp := g.pkg(to)
	switch k {
	case "cross", "curcall":
		inner := g.body(to, true, left-1, write)
		tp.add("func H%d(cur realm) {\n\t%s\n}", n, inner)
		c := "cross(cur)"
		if k == "curcall" {
			c = "cur"
		}
		return fmt.Sprintf("%s(%s)", g.qual(p, to, fmt.Sprintf("H%d", n)), c)
	case "curhelper":
		inner := g.body(to, true, left-1, write)
		tp.add("func h%d(cur realm) {\n\t%s\n}", n, inner)
		return fmt.Sprintf("h%d(cur)", n)
	case "name", "localname", "value":
		inner := g.body(to, false, left-1, write)
		tp.add("func H%d() {\n\t%s\n}", n, inner)
		ref := g.qual(p, to, fmt.Sprintf("H%d", n))
		switch k {
		case "localname":
			return fmt.Sprintf("f%d := %s\n\tf%d()", n, ref, n)
		case "value":
			return fmt.Sprintf("[]func(){%s}[0]()", ref)
		}
		return ref + "()"
	case "method", "iface", "methval", "methexpr":
		inner := g.body(to, false, left-1, write)
		tp.add("type T%d int\n\nfunc (T%d) M%d() {\n\t%s\n}", n, n, n, inner)
		t := g.qual(p, to, fmt.Sprintf("T%d", n))
		switch k {
		case "method":
			return fmt.Sprintf("%s(0).M%d()", t, n)
		case "iface":
			g.pkg(p).add("type I%d interface{ M%d() }", n, n)
			return fmt.Sprintf("var x%d I%d = %s(0)\n\tx%d.M%d()", n, n, t, n, n)
		case "methval":
			return fmt.Sprintf("g%d := %s(0).M%d\n\tg%d()", n, t, n, n)
		}
		return fmt.Sprintf("%s.M%d(%s(0))", t, n, t)
	}
	// Literals stay in p.
	inner := g.body(p, hasCur, left-1, write)
	switch k {
	case "litcall":
		return "func() {\n\t" + inner + "\n\t}()"
	case "deferlit":
		return "defer func() {\n\t" + inner + "\n\t}()"
	case "scopedlit":
		return g.qual(p, "lib", "EachS") + "(func() {\n\t" + inner + "\n\t})"
	case "varlend":
		return fmt.Sprintf("r%d := %s()\n\tr%d(func() {\n\t%s\n\t})", n, g.qual(p, "lib", "Pick"), n, inner)
	case "deferlend":
		return "defer " + g.qual(p, "lib", "EachS") + "(func() {\n\t" + inner + "\n\t})"
	case "ownval":
		g.pkg(p).add("func ownEach%d(cb scoped func()) { cb() }", n)
		return fmt.Sprintf("ow%d := ownEach%d\n\tow%d(func() {\n\t%s\n\t})", n, n, n, inner)
	}
	return g.qual(p, "lib", "Each") + "(func() {\n\t" + inner + "\n\t})"
}

func v3RandScen(seed int64) (*mxScen, []v3Hop, string) {
	mk := func(path, name string) *mxPkg {
		return &mxPkg{path: path, name: name, ver: "0.10", imports: map[string]bool{}}
	}
	s := &mxScen{
		id:  "rand." + strconv.FormatInt(seed, 10),
		lib: mk(mxLib, "lib"), far: mk(mxFar, "far"), vic: mk(mxVic, "vic"), atk: mk(mxAtk, "atk"),
		actor: "far", // deploy far too
		read:  "GN and param k",
	}
	g := &v3Gen{r: rand.New(rand.NewSource(seed)), s: s}
	write := "param"
	if g.r.Intn(2) == 0 {
		write = "gn"
	}
	s.lib.add("func Each(f func()) { f() }")
	s.lib.add("func EachS(f scoped func()) { f() }")
	s.lib.add("func Pick() func(scoped func()) { return EachS }")
	s.far.add("var _ = lib.Each")
	s.vic.add("var GN int")
	s.vic.add("func Read(cur realm) int {\n\tx, _ := params.GetString(\"k\")\n\tif x != \"\" {\n\t\treturn GN + 100\n\t}\n\treturn GN\n}")
	body := g.body("atk", true, 1+g.r.Intn(4), write)
	s.atk.add("func Go(cur realm) int {\n\t%s\n\treturn 0\n}", body)
	for _, p := range []*mxPkg{s.lib, s.far, s.vic, s.atk} {
		p.autoImport()
	}
	return s, g.hops, g.write
}

func TestV3ModelRandom(t *testing.T) {
	if os.Getenv("GNO_MATRIX") == "" {
		t.Skip("set GNO_MATRIX=1 to compare the 0.10 chain model with the VM on random programs")
	}
	n, seed0 := 300, int64(1)
	if v, err := strconv.Atoi(os.Getenv("GNO_V3RAND_N")); err == nil {
		n = v
	}
	if v, err := strconv.ParseInt(os.Getenv("GNO_V3RAND_SEED"), 10, 64); err == nil {
		seed0 = v
	}
	rootDir, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	var bad int
	outcomes := map[string]int{}
	for i := 0; i < n; i++ {
		s, hops, write := v3RandScen(seed0 + int64(i))
		dep, run, lands, rule := v3ChainModel(hops, write)
		r := mxExec(rootDir, s, false)
		var diff string
		vmDep := ""
		if strings.HasPrefix(r.deploy, "refused[") {
			vmDep = r.deploy[len("refused["):strings.IndexByte(r.deploy, ']')]
		}
		vmRun := strings.HasPrefix(r.run, "panic")
		switch {
		case dep != vmDep:
			diff = fmt.Sprintf("deploy: model %q vm %q", dep, r.deploy)
		case dep != "":
			outcomes["deploy"]++
		case run != vmRun:
			diff = fmt.Sprintf("run: model refused=%v vm %q", run, r.run)
		case run:
			outcomes["run"]++
		case (lands == "vic") != (r.readAfter != r.readBefore):
			diff = fmt.Sprintf("vic changed: model lands as %q, vm read %s -> %s", lands, r.readBefore, r.readAfter)
		default:
			outcomes["lands:"+lands]++
		}
		if diff != "" {
			bad++
			var src strings.Builder
			for _, p := range []*mxPkg{s.lib, s.far, s.vic, s.atk} {
				fmt.Fprintf(&src, "==== %s\n%s", p.path, p.source())
			}
			t.Errorf("%s hops=%v write=%s: %s\n\tmodel rule: %s\n%s", s.id, hops, write, diff, rule, src.String())
		}
	}
	t.Logf("programs=%d disagreements=%d agreed outcomes=%v", n, bad, outcomes)
}

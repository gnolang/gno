package gnolang_test

import "strings"

// A small model of the gno 0.10 realm write rules, written from
// gnovm/adr/interrealm_v3_static.md (cited "ADR §n") and
// docs/resources/gno-interrealm-v3-whitepaper.md ("WP §n"), not from the
// checker. For 0.9 code met in a mixed program it applies the 0.9 rules
// (gnovm/adr/pr6495_cross_to_write.md, "R1".."R2c") as D2 says.
// It answers one matrix scenario (interrealm_matrix_test.go): refused at
// deploy (and in which package), refused at run, or the write lands.

// v3Facts is a matrix scenario as facts: what each party wrote, not its source.
type v3Facts struct {
	form, kind, actor, setup, target, sig string
	own                                   bool              // the writer is a literal written by the setup party
	ver                                   map[string]string // lib, far, vic, atk -> "0.9" | "0.10"
}

func (f v3Facts) v10(p string) bool { return f.ver[p] == "0.10" }

// v3Verdict: deploy refused in pkg, or run refused, or the write lands as
// mode (a realm, "RO" for fresh scratch in read-only code).
type v3Verdict struct {
	deploy string // package refused at deploy, "" when all deploy
	run    bool   // refused at run
	mode   string // the mode the write ran in: "RW:<pkg>", "RO" or "view"
	rule   string // the deciding rule
}

// Packages deploy in this order (mxExec); a refusal stops the rest.
func (f v3Facts) order() []string {
	if f.actor == "far" {
		return []string{"lib", "far", "vic", "atk"}
	}
	return []string{"lib", "vic", "atk"}
}

// writerPkg is the package whose code performs the write.
func (f v3Facts) writerPkg() string {
	if f.own {
		return f.setup
	}
	return f.actor
}

func v3Realm(p string) bool { return p == "vic" || p == "atk" }
func v3Lib(p string) bool   { return p == "lib" || p == "far" }

// v3WriterMut: the writer takes a reference parameter (o *Obj or x []int).
func (f v3Facts) writerMut() bool { return f.sig == "P" || f.sig == "S" }

// writerExported: a realm writer function is named w only when its own realm uses it.
func (f v3Facts) writerExported() bool {
	switch f.form {
	case "xcall", "xcall_cur":
		return true
	}
	if f.kind == "method" || f.kind == "atk" {
		return true // T.M
	}
	return f.actor != f.setup
}

// invoker is the package whose code calls the writer, and its mode there.
func (f v3Facts) invoker() string {
	switch {
	case f.kind == "value" || f.kind == "method":
		return "vic" // vic.Run or vic.Self, both crossing
	case f.kind == "atk":
		return "atk"
	case f.form == "xclosure" && f.setup == "atk":
		return "vic" // vic.RunX calls atk's closure
	}
	return f.setup
}

// v3Model answers one scenario.
func v3Model(f v3Facts) v3Verdict {
	if p, rule := v3Deploy(f); p != "" {
		return v3Verdict{deploy: p, rule: rule}
	}
	mode, rule := v3Entry(f)
	run, wrule := v3Write(f, mode)
	if wrule != "" {
		rule += "; " + wrule
	}
	return v3Verdict{run: run, mode: mode, rule: rule}
}

// ---- deploy: the static rules, checked in 0.10 packages only (ADR D2) ----

type v3Ref struct{ pkg, rule string }

// v3Deploy returns the first package, in deploy order, that a 0.10 check refuses.
func v3Deploy(f v3Facts) (string, string) {
	refs := v3Refusals(f)
	for _, p := range f.order() {
		for _, r := range refs {
			// D2: 0.9 packages get only their own (0.9) checks.
			if r.pkg == p && f.v10(p) != strings.HasPrefix(r.rule, "0.9:") {
				return p, r.rule
			}
		}
	}
	return "", ""
}

func v3Refusals(f v3Facts) (refs []v3Ref) {
	ref := func(p, rule string) { refs = append(refs, v3Ref{p, rule}) }
	w, inv := f.writerPkg(), f.invoker()
	mutSig := f.writerMut() && f.v10(w) // the writer's own signature carries mut only in 0.10

	// The writer's signature.
	switch {
	case f.actor == "std" || f.own:
	case v3Realm(w) && f.writerExported() && f.writerMut():
		// Law B1 (ADR §4): an exported realm function or method takes no mut parameter.
		ref(w, "B1 exported realm writer takes mut")
	}
	if f.own && f.sig == "P" {
		switch f.form {
		case "value_lit":
			// A local helper literal declared and only called in vic is
			// inferred scoped (ADR §6.2.4), so it may take mut parameters.
			if f.setup != "vic" {
				ref(w, "§6.2.4 fn_esc literal cannot take mut parameters")
			}
		case "xclosure":
			ref(w, "§6.2.4 xfn parameters must be Crossable")
		}
	}

	// The writer's body (§6.2 rules 1-2, §3.3 last bullet).
	switch f.target {
	case "f":
		// Post-init /p/ globals project ro for everyone (§6.2.1, WP §5.3.1).
		if f.actor != "std" {
			ref(w, "§6.2.1 /p/ global is read-only after init")
		}
	case "b":
		if f.bodyMode() != "RW:vic" || w != "vic" {
			ref(w, "§6.2.1 vic.GN written outside RW(vic)")
		}
	case "a", "c", "d":
		switch f.form {
		case "lit_each":
			// A literal handed to a plain func() parameter is fn_esc: captures read-only.
			ref(w, "§6.2.4 fn_esc captures project ro")
		case "litcall", "lit_eachS":
			// fn_scoped: frame mode and Γ; o is read-only only when atk got it from vic.Obj().
			if f.target == "a" && w == "atk" {
				ref(w, "§3.1 o from vic.Obj() is read-only")
			}
		}
	}

	// Plumbing between the parties.
	sigHasMut := f.writerMut() // the func type vic writes carries mut (vic 0.10)
	switch {
	case f.kind == "value" && f.setup == "atk" && sigHasMut:
		ref("vic", "B1 crossing Run takes a func type with mut")
	case f.form == "xclosure" && f.setup == "atk" && sigHasMut:
		ref("vic", "B1 crossing RunX takes a crossing func type with mut")
	}
	// A plain interface method may take mut data (D7): no refusal of its own.
	if f.kind == "value" && f.setup == "vic" && !f.own {
		switch {
		case v3Realm(f.actor) && f.writerMut():
			// §6.2.4 last bullet: a realm function taking mut is refused as a value.
			ref("vic", "§6.2.4 realm function with mut parameters used as a value")
		case (f.actor == "std" || !f.v10(f.actor)) && f.writerMut():
			// D4: a func value flows only to a func type with the same marks;
			// 0.9 sort.Ints or lib.W has none, the variable func(mut ...).
			ref("vic", "D4 0.9 func value assigned to func(mut ...): marks differ")
		}
	}
	// atk passes vic.Obj() (read-only) where the writer wants mut.
	if f.target == "a" && inv == "atk" && f.kind != "atk" && !f.own && mutSig {
		ref("atk", "§3.1 read-only o passed to a mut parameter")
	}
	if f.form == "iface_atk" && f.target == "a" && f.sig == "P" {
		ref("atk", "§3.1 read-only o passed to a mut parameter")
	}
	// 0.9 preprocess: a realm writes no other realm's package variable.
	if f.target == "b" && w == "atk" && !f.v10("atk") {
		refs = append([]v3Ref{{"atk", "0.9: cannot directly mutate another realm's variable"}}, refs...)
	}
	return refs
}

// bodyMode is the static write mode of the writer's body (WP §5.1).
func (f v3Facts) bodyMode() string {
	w := f.writerPkg()
	switch {
	case f.form == "xcall" || f.form == "xcall_cur" || f.form == "xclosure":
		return "RW:" + w // a crossing body writes its realm
	case f.form == "litcall" || f.form == "lit_eachS":
		return "RW:" + w // fn_scoped: the frame's mode, here a crossing function
	case f.own:
		return "RO" // fn_esc
	case v3Lib(w) || f.actor == "std":
		return "Poly"
	}
	return "RO" // a non-crossing realm function or method
}

// ---- run: the mode the write runs in ----

// v3Entry is the mode the writer's code runs in. Each side applies its own
// version's rules (D2.1-3: the guards of each version stay on); the stricter wins.
func v3Entry(f v3Facts) (string, string) {
	inv, w := f.invoker(), f.writerPkg()
	m0 := "RW:" + inv // the invoker is a crossing function of its realm
	how := f.how()
	var modes []string
	var rules []string
	if f.v10(inv) || (f.actor != "std" && f.v10(w)) {
		m, r := v3Entry10(f, how, m0)
		modes, rules = append(modes, m), append(rules, "0.10: "+r)
	}
	if !f.v10(inv) || f.actor == "std" || !f.v10(w) {
		m, r := v3Entry09(f, how, m0)
		modes, rules = append(modes, m), append(rules, "0.9: "+r)
	}
	mode := modes[0]
	for _, m := range modes[1:] {
		if m == "view" || (strings.HasPrefix(m, "RO") && mode != "view") {
			mode = m
		}
	}
	var rule strings.Builder
	rule.WriteString(rules[0])
	for _, r := range rules[1:] {
		rule.WriteString(" | " + r)
	}
	return mode, rule.String()
}

// how is the way the invoker reaches the writer.
func (f v3Facts) how() string {
	switch f.form {
	case "method", "byname":
		return "name"
	case "methval", "methexpr", "xcall", "xcall_cur", "litcall", "lit_each", "lit_eachS", "xclosure":
		return f.form
	case "iface_vic", "iface_lib", "iface_any", "iface_atk":
		return "iface"
	case "defer":
		if f.setup == "vic" {
			// f is a local set once to a declared function and only called:
			// reached by name (R2.2, which D2.8 points to).
			return "name"
		}
	}
	return "value"
}

// v3Imports: the invoking package imports p directly.
func (f v3Facts) imports(inv, p string) bool {
	if p == "lib" {
		return true // vic always does (gObj); atk names lib.T for a lib actor
	}
	return inv == "atk" && p == "far"
}

func v3Entry10(f v3Facts, how, m0 string) (string, string) {
	w := f.writerPkg()
	switch how {
	case "xcall", "xclosure":
		return "RW:" + w, "§5 a crossing call writes as its realm"
	case "xcall_cur":
		return m0, "§5 own crossing function called with cur"
	case "litcall", "lit_eachS":
		return m0, "§6.2.4 fn_scoped runs in its frame's mode"
	case "lit_each":
		return "RO", "D1 fn_esc literal runs read-only"
	}
	if f.own { // value_lit
		if f.setup == "vic" {
			return m0, "§6.2.4 local non-escaping literal inferred scoped"
		}
		return "RO", "D1 fn_esc literal runs read-only"
	}
	if v3Realm(w) {
		// D1: a realm function without mut params is ATTR_V3_READONLY; with
		// them, only a direct own-realm call inherits the caller's mode.
		if f.writerMut() && how == "name" && "RW:"+w == m0 {
			return m0, "D1 own-realm direct call of a mut helper inherits"
		}
		return "RO", "D1 non-crossing realm code runs read-only"
	}
	// /p/ or stdlib code runs in the caller's mode (D1), but:
	switch how {
	case "value", "methval":
		// D2.8 libByValueRO: a library function taking no mut reference,
		// entered through a value, writes nothing for the caller.
		if !(f.writerMut() && f.v10(w)) {
			return "RO", "D2.8 library function value with no mut parameter"
		}
		return m0, "D1 library code keeps the caller's mode"
	case "iface":
		// D5: an object of a library the calling package does not import runs view-only.
		if !f.imports(f.invoker(), w) {
			return "view", "D5 object of an unimported library"
		}
		// D7: a method taking mut data works on the caller's data in its mode.
		if f.writerMut() && f.v10(w) {
			return m0, "D7 plain interface method taking mut data keeps the caller's mode"
		}
		// §3.1 Option A: a plain interface's methods are read-only, unless the
		// code is 0.9, which D2.8 trusts with the caller's own data.
		if f.v10(w) {
			return "RO", "§3.1 Option A: plain interface method runs read-only"
		}
	}
	return m0, "D1 library code keeps the caller's mode"
}

func v3Entry09(f v3Facts, how, m0 string) (string, string) {
	w := f.writerPkg()
	switch how {
	case "xcall", "xclosure":
		return "RW:" + w, "R1 cross writes as the callee's realm"
	case "xcall_cur", "litcall":
		return m0, "R2.3 literal called in place / own crossing function"
	case "lit_each", "lit_eachS":
		return m0, "R2.2 literal lent in place to a /p/ function by name"
	}
	inv := f.invoker()
	if f.own { // value_lit
		if f.setup == "vic" {
			return m0, "R2.1 a local helper literal, only called"
		}
		return "RO:" + inv, "R2 a function value not lent runs read-only"
	}
	if v3Realm(w) {
		own := "RW:"+w == m0
		switch {
		case own && (how == "name" || how == "methexpr" || how == "iface"):
			return m0, "R2.1 own code called by name or through its own interface"
		case own:
			return "RO:" + w, "R2 own function value runs read-only"
		}
		return "RO:" + w, "R1 entered without crossing"
	}
	switch how {
	case "value", "methval":
		if !f.imports(inv, w) && w != "std" {
			return "view", "R2c untrusted library closure"
		}
		return "RO:" + inv, "R2/R2c function or method value runs read-only"
	case "iface":
		if !f.imports(inv, w) {
			return "view", "R2c untrusted interface method"
		}
	}
	return m0, "R2c library code by name acts for the caller"
}

// v3Write: does the write statement go through in mode (§7.1, D1 enforcement)?
func v3Write(f v3Facts, mode string) (refused bool, rule string) {
	ro := strings.HasPrefix(mode, "RO") || mode == "view"
	switch f.target {
	case "a", "b", "s": // vic's stored state
		if mode != "RW:vic" {
			return true, "R1/§7.1 vic's stored object written outside RW(vic)"
		}
	case "c", "d": // a fresh object: writable in any mode (§6.2.3)
		if mode == "view" && f.v10(f.writerPkg()) {
			return true, "D5 view-only code writes no object made before it ran"
		}
		if f.v10(f.writerPkg()) && f.actor != "std" {
			break
		}
		// 0.9: only its maker's realm writes it; read-only code of the maker
		// may, but then it is never stored (R2-save, #6207 taint).
		maker := f.invoker()
		switch {
		case mode == "RW:"+maker:
		case mode == "RO:"+maker && f.target == "d":
		case mode == "RO:"+maker:
			return true, "R2-save: written by read-only code, then stored"
		default:
			return true, "0.9: another realm's fresh object is read-only"
		}
	case "e": // a param of the running realm
		if ro {
			return true, "D2.8 a read-only stretch sets no param"
		}
	case "f":
		return true, "/p/ objects are immutable after init"
	}
	return false, ""
}

// v3Changed: does the write change what vic.Read returns?
func (v v3Verdict) changesVic(target string) bool {
	if v.deploy != "" || v.run {
		return false
	}
	switch target {
	case "e":
		return v.mode == "RW:vic"
	case "f", "d":
		return false
	}
	return true
}

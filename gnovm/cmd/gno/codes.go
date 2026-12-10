package main

import (
	"regexp"
	"sort"
)

// codeInfo describes one stable diagnostic code. A code never changes
// meaning; the message text may improve without changing the code.
type codeInfo struct {
	Code   string // e.g. "GNO2007"
	Title  string // one line, shown by `gno explain` lists
	Text   string // what is wrong and why
	Wrong  string // a short snippet that triggers it
	Right  string // the same snippet, fixed
	Help   string // what to do, printed as `help:`
	Anchor string // section of docs/resources/gno-interrealm.md, if any

	// match classifies a message to this code. It is matched against the
	// message only, so the VM's refusal text is not changed.
	match *regexp.Regexp
	// skip, if set, vetoes a match (Go regexp has no negative lookahead).
	skip *regexp.Regexp
	// Literal is a fixed part of the message that must exist in the VM
	// source; a test keeps the table in step with the code that panics.
	Literal string
}

const interrealmDoc = "https://github.com/gnolang/gno/blob/master/docs/resources/gno-interrealm.md"

// DocURL returns the documentation link for the code, or "".
func (ci *codeInfo) DocURL() string {
	if ci.Anchor == "" {
		return ""
	}
	return interrealmDoc + "#" + ci.Anchor
}

// Numbering: GNO1xxx general (Go type checker), GNO2xxx interrealm rules.
// A new code takes the next free number in its group; a code is never
// renumbered, reused or given a new meaning. See docs/resources/gno-diagnostics.md.
var codeTable = []*codeInfo{
	{
		Code:    "GNO1001",
		Title:   "import is not used",
		Text:    "The file imports a package but never refers to it. Gno, like Go, refuses unused imports.",
		Wrong:   "import \"strings\"\n\nfunc F() int { return 1 }",
		Right:   "func F() int { return 1 }",
		Help:    "remove the import",
		match:   regexp.MustCompile(`^"[^"]+" imported (as \w+ )?and not used$`),
		Literal: "",
	},
	{
		Code:    "GNO2001",
		Title:   "crossing function declared outside a realm",
		Text:    "A function whose first parameter is `cur realm` is a crossing function: calling it can switch to the realm that declares it. Only realms (/r/) have a realm to switch to, so pure packages (/p/) cannot declare one.",
		Wrong:   "package mylib // gno.land/p/demo/mylib\n\nfunc Set(cur realm, v int) {}",
		Right:   "package mylib // gno.land/p/demo/mylib\n\nfunc Set(v int) {}",
		Help:    "drop the `cur realm` parameter, or move the function into a realm (/r/) package",
		Anchor:  "crossing-functions-and-crossing-methods",
		match:   regexp.MustCompile(`^crossing function (literal )?\(realm first argument\) declared in non-realm package`),
		Literal: "(realm first argument) declared in non-realm package",
	},
	{
		Code:    "GNO2002",
		Title:   "misplaced .origin",
		Text:    "`.origin` names the realm that started the transaction. It is only accepted as the first argument of a crossing call.",
		Wrong:   "x := .origin",
		Right:   "Foo(.origin, x)",
		Help:    "pass `.origin` only as the first argument of a crossing-function call",
		Anchor:  "realm-context-rules",
		match:   regexp.MustCompile(`^\.origin can only be used as the first argument to a crossing function`),
		Literal: ".origin can only be used as the first argument to a crossing function",
	},
	{
		Code:    "GNO2003",
		Title:   "cross() takes exactly one argument",
		Text:    "`cross(rlm)` wraps the realm you are entering as. It takes the in-scope realm value and nothing else.",
		Wrong:   "other.Set(cross(cur, 1))",
		Right:   "other.Set(cross(cur), 1)",
		Help:    "write `cross(cur)` with the realm as the only argument",
		Anchor:  "crossing-functions-and-crossing-methods",
		match:   regexp.MustCompile(`^cross takes exactly one argument`),
		Literal: "cross takes exactly one argument: the in-scope realm",
	},
	{
		Code:    "GNO2004",
		Title:   "cross() argument is not a plain name",
		Text:    "The argument of `cross(...)` must be a realm variable written as a bare name, so the checker can see which realm is meant.",
		Wrong:   "other.Set(cross(getRealm()), 1)",
		Right:   "other.Set(cross(cur), 1)",
		Help:    "bind the realm to a name first, usually `cur`, and pass that name",
		Anchor:  "crossing-functions-and-crossing-methods",
		match:   regexp.MustCompile(`^cross argument must be a bare realm-typed identifier`),
		Literal: "cross argument must be a bare realm-typed identifier",
	},
	{
		Code:    "GNO2005",
		Title:   "cross() used outside a crossing call",
		Text:    "`cross(rlm)` only means something as the first argument of a call to a crossing function; anywhere else it would mint a realm nobody enters.",
		Wrong:   "r := cross(cur)",
		Right:   "other.Set(cross(cur), 1)",
		Help:    "use `cross(cur)` only as the first argument of a crossing-function call",
		Anchor:  "crossing-functions-and-crossing-methods",
		match:   regexp.MustCompile(`^cross\(rlm\) can only be used as the first argument to a crossing-function call`),
		Literal: "cross(rlm) can only be used as the first argument to a crossing-function call",
	},
	{
		Code:    "GNO2006",
		Title:   "crossing() is reserved",
		Text:    "The old `crossing()` marker was replaced by the `cur realm` first parameter.",
		Wrong:   "func Set(v int) {\n\tcrossing()\n}",
		Right:   "func Set(cur realm, v int) {}",
		Help:    "remove `crossing()` and declare `cur realm` as the first parameter",
		Anchor:  "definition",
		match:   regexp.MustCompile(`^crossing\(\) is reserved and deprecated`),
		Literal: "crossing() is reserved and deprecated",
	},
	{
		Code:   "GNO2007",
		Title:  "crossing call without a realm argument",
		Text:   "A crossing function takes the realm as its first argument. The caller must say whether it stays in its own realm (`cur`) or enters the callee's realm (`cross(cur)`).",
		Wrong:  "other.Set(1)",
		Right:  "other.Set(cross(cur), 1) // enter other's realm\nSet(cur, 1)              // same realm, keep identity",
		Help:   "pass `cur` (stay) or `cross(cur)` (enter the callee's realm) as the first argument",
		Anchor: "realm-context-rules",
		// The second form is the type checker's view of the same mistake.
		match: regexp.MustCompile(`^missing realm argument in calling crossing function call|^not enough arguments in call to (?s:.*)\bwant \((\w+\.)?realm[,)]`),
		// A realm already passed means a later argument is missing.
		skip:    regexp.MustCompile(`\bhave \((\w+\.)?realm[,)]`),
		Literal: "missing realm argument in calling crossing function call",
	},
	{
		Code:    "GNO2008",
		Title:   "bad first argument to a crossing function",
		Text:    "The first argument of a crossing call must be `cur` or `cross(rlm)`; any other realm-typed expression could carry a stale identity.",
		Wrong:   "other.Set(saved, 1)",
		Right:   "other.Set(cross(cur), 1)",
		Help:    "pass `cur` or `cross(cur)` as the first argument",
		Anchor:  "realm-context-rules",
		match:   regexp.MustCompile("^only `cur` or `cross\\(rlm\\)` (are )?allowed as (the )?first arg"),
		Literal: "only `cur` or `cross(rlm)` a",
	},
	{
		Code:    "GNO2009",
		Title:   "cur-call into another realm",
		Text:    "Passing `cur` keeps the caller's identity, which is only allowed for crossing functions of the caller's own realm. Calling another realm's crossing function must enter that realm.",
		Wrong:   "other.Set(cur, 1)",
		Right:   "other.Set(cross(cur), 1)",
		Help:    "write `cross(cur)` to enter the other realm",
		Anchor:  "realm-context-rules",
		match:   regexp.MustCompile(`^cannot cur-call to external realm function`),
		Literal: "cannot cur-call to external realm function",
	},
	{
		Code:    "GNO2010",
		Title:   "only the enclosing cur may be passed",
		Text:    "Inside a crossing function, the realm passed on to another crossing call must be that function's own `cur` parameter.",
		Wrong:   "func F(cur realm, r realm) { other.Set(cross(r), 1) }",
		Right:   "func F(cur realm) { other.Set(cross(cur), 1) }",
		Help:    "pass the enclosing function's `cur`",
		Anchor:  "realm-context-rules",
		match:   regexp.MustCompile("^only the `cur` argument of a containing crossing function maybe passed by cross-call"),
		Literal: "only the `cur` argument of a containing crossing function maybe passed by cross-call",
	},
	{
		Code:    "GNO2011",
		Title:   "deferred crossing call",
		Text:    "`defer f(cross(cur))` is refused because the deferred call runs without a fresh realm for the callee.",
		Wrong:   "defer other.Set(cross(cur), 1)",
		Right:   "defer func() { other.Set(cross(cur), 1) }()",
		Help:    "wrap the call in a closure: `defer func() { f(cross(cur), ...) }()`",
		Anchor:  "crossing-functions-and-crossing-methods",
		match:   regexp.MustCompile("^crossing call `cross\\(rlm\\)` cannot be deferred directly"),
		Literal: "crossing call `cross(rlm)` cannot be deferred directly",
	},
	{
		Code:    "GNO2012",
		Title:   "address of cur",
		Text:    "`cur` is fixed for the life of the frame; a pointer to it would be a way to rebind it. `realm` is an interface, so a *realm is never needed.",
		Wrong:   "p := &cur",
		Right:   "helper(cur)",
		Help:    "pass `cur` by value",
		Anchor:  "captured-realm-values-cur-realm",
		match:   regexp.MustCompile("^cannot take the address of a realm-typed `cur`"),
		Literal: "cannot take the address of a realm-typed `cur`",
	},
	{
		Code:    "GNO2013",
		Title:   "realm parameter not named cur",
		Text:    "The first realm parameter of a crossing function must be named `cur`, so a reader can tell a crossing function at a glance.",
		Wrong:   "func Set(r realm, v int) {}",
		Right:   "func Set(cur realm, v int) {}",
		Help:    "rename the first realm parameter to `cur`",
		Anchor:  "definition",
		match:   regexp.MustCompile("^a crossing function's first realm argument must have name `cur`"),
		Literal: "a crossing function's first realm argument must have name `cur`",
	},
	{
		Code:    "GNO2014",
		Title:   "cur used for a later realm parameter",
		Text:    "Only the first realm parameter of a crossing function may be named `cur`.",
		Wrong:   "func F(a int, cur realm) {}",
		Right:   "func F(cur realm, a int) {}",
		Help:    "move `cur realm` to the first parameter, or rename the later one",
		Anchor:  "definition",
		match:   regexp.MustCompile("^only the first realm type argument of a crossing function may have name `cur`"),
		Literal: "only the first realm type argument of a crossing function may have name `cur`",
	},
	{
		Code:    "GNO2015",
		Title:   "reassigning cur",
		Text:    "`cur` names the realm this frame runs as; that binding is fixed for the life of the frame.",
		Wrong:   "cur = other",
		Right:   "r := other // use a new name",
		Help:    "use a new variable instead of assigning to `cur`",
		Anchor:  "captured-realm-values-cur-realm",
		match:   regexp.MustCompile("^cannot (reassign the crossing `cur` parameter|assign to a realm-typed `cur` in a range clause)"),
		Literal: "cannot reassign the crossing `cur` parameter",
	},
	{
		Code:    "GNO2016",
		Title:   "cur declared where it is not a crossing parameter",
		Text:    "`cur` is a contextual keyword: it may only be declared as the first parameter of a crossing function.",
		Wrong:   "cur := 1",
		Right:   "c := 1",
		Help:    "pick another name",
		Anchor:  "definition",
		match:   regexp.MustCompile("^`cur` is a contextual keyword"),
		Literal: "`cur` is a contextual keyword",
	},
	{
		Code:    "GNO2017",
		Title:   "realm value stored",
		Text:    "Realm values are tied to a call frame and are never saved in realm state.",
		Wrong:   "var saved realm\nfunc Keep(cur realm) { saved = cur }",
		Right:   "var owner address\nfunc Keep(cur realm) { owner = cur.Address() }",
		Help:    "store what you need from the realm (its address or path), not the realm",
		Anchor:  "realm-values-are-never-persisted",
		match:   regexp.MustCompile(`^cannot persist realm value`),
		Literal: "cannot persist realm value",
	},
	{
		Code:    "GNO2018",
		Title:   "write to a readonly tainted value",
		Text:    "A value reached through another realm's object is readonly from here: the owning realm must change it.",
		Wrong:   "other.Items = append(other.Items, x)",
		Right:   "other.AddItem(cross(cur), x)",
		Help:    "call a method or crossing function of the realm that owns the value",
		Anchor:  "readonly-taint-specification",
		match:   regexp.MustCompile(`^cannot (append to|copy to|delete from) readonly tainted (slice|map)|^cannot directly modify readonly tainted object`),
		Literal: "readonly tainted",
	},
	{
		Code:    "GNO2019",
		Title:   "readonly value converted",
		Text:    "Converting a readonly or externally stored value, or converting to another realm's type, would drop the readonly mark.",
		Wrong:   "b := MyBytes(other.Data)",
		Right:   "b := MyBytes(append([]byte(nil), other.Data...))",
		Help:    "copy the value first, or convert inside the realm that owns it",
		Anchor:  "readonly-taint-specification",
		match:   regexp.MustCompile(`^illegal conversion (of readonly or externally stored value|to external realm type)`),
		Literal: "illegal conversion ",
	},
	{
		Code:    "GNO2020",
		Title:   "stale or foreign realm value",
		Text:    "The realm value used is not the frame's live `cur`: it was captured in another frame, taken from a sibling, or rebound.",
		Wrong:   "other.Set(cross(saved), 1)",
		Right:   "other.Set(cross(cur), 1)",
		Help:    "pass the caller's own `cur` unchanged",
		Anchor:  "captured-realm-values-cur-realm",
		match:   regexp.MustCompile(`^cross: rlm is not the current cur|^Sub: |^crossing function .* was entered without cross\(\)`),
		Literal: "cross: rlm is not the current cur",
	},
	{
		Code:    "GNO2021",
		Title:   "cross-call of a non-crossing function",
		Text:    "`cross(cur)` enters the callee's realm, so the callee must be a crossing function (first parameter `cur realm`).",
		Wrong:   "other.Get(cross(cur))",
		Right:   "other.Get()",
		Help:    "call it without `cross(...)`, or make it a crossing function",
		Anchor:  "crossing-functions-and-crossing-methods",
		match:   regexp.MustCompile(`^cannot cross-call a non-crossing function|^non-crossing function in cross call|^expected crossing function in a realm package`),
		Literal: "cannot cross-call a non-crossing function",
	},
	{
		Code:    "GNO2022",
		Title:   "private realm value stored elsewhere",
		Text:    "Objects, functions, types and packages of a private realm cannot be saved in another realm's state.",
		Wrong:   "other.Keep(cross(cur), privateObj)",
		Right:   "other.Keep(cross(cur), privateObj.ID())",
		Help:    "store a plain value (an ID, a copy) instead of the private realm's object",
		Anchor:  "realm-boundaries",
		match:   regexp.MustCompile(`^cannot persist (object|function or method|bound method|package|object of type defined in) .*the private realm`),
		Literal: "from the private realm",
	},
}

var codeIndex = func() map[string]*codeInfo {
	m := make(map[string]*codeInfo, len(codeTable))
	for _, ci := range codeTable {
		if m[ci.Code] != nil {
			panic("duplicate diagnostic code " + ci.Code)
		}
		m[ci.Code] = ci
	}
	return m
}()

// classifyMsg returns the code that matches msg, or nil.
func classifyMsg(msg string) *codeInfo {
	for _, ci := range codeTable {
		if ci.match.MatchString(msg) && (ci.skip == nil || !ci.skip.MatchString(msg)) {
			return ci
		}
	}
	return nil
}

func sortedCodes() []*codeInfo {
	out := append([]*codeInfo(nil), codeTable...)
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

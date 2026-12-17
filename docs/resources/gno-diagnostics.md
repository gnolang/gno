# Diagnostics: codes, formats and `gno explain`

`gno lint` reports each problem with a stable code such as `GNO2007`. The
code names the rule that was broken; the message text may improve over time,
the code does not change. Codes cover the interrealm rules, which are the
hardest refusals to read from the message alone.

## Output formats

`gno lint -format=<text|human|json>` picks the output. `text` is the default
and its bytes are unchanged, so existing scripts keep working.

Given this realm, which calls another realm's crossing function without a
realm argument and imports a package it never uses:

```go
package alpha

import (
	"strings"

	"gno.land/r/test/beta"
)

func Do(cur realm) {
	beta.Set(1) // beta.Set is `func Set(cur realm, v int)`
}
```

### text (default)

```
alpha/alpha.gno:10:12: not enough arguments in call to beta.Set
	have (number)
	want (beta.realm, int) (code=gnoTypeCheckError)
alpha/alpha.gno:4:2: "strings" imported and not used (code=gnoTypeCheckError)
```

### human

The source line with a caret under the problem, then help, a suggested fix,
and where to read more:

```
error[GNO2007]: not enough arguments in call to beta.Set
	have (number)
	want (beta.realm, int)
  --> alpha/alpha.gno:10:12
   |
10 | 	beta.Set(1)
   | 	          ^
  = help: pass `cur` (stay) or `cross(cur)` (enter the callee's realm) as the first argument
  = fix (maybe-incorrect): enter the callee's realm with `cross(cur)`
  = note: run `gno explain GNO2007` for details
  = see: https://github.com/gnolang/gno/blob/master/docs/resources/gno-interrealm.md#realm-context-rules
error[GNO1001]: "strings" imported and not used
  --> alpha/alpha.gno:4:2
  |
4 | 	"strings"
  | 	^
  = help: remove the import
  = fix (machine-applicable): remove the import
  = note: run `gno explain GNO1001` for details
```

### json

One object per line, for editors, CI and agents. Fields: `kind` (the old
`code=` value), `code`, `severity`, `message`, `location`, `span`, `title`,
`help`, `fixes`, `doc_url`. Each fix lists exact edits (`span` plus
`new_text`, columns 1-based, end exclusive):

```json
{"kind":"gnoTypeCheckError","code":"GNO2007","severity":"error","message":"not enough arguments in call to beta.Set\n\thave (number)\n\twant (beta.realm, int)","location":"alpha/alpha.gno:10:12","span":{"file":"alpha/alpha.gno","line":10,"col":12},"title":"crossing call without a realm argument","help":["pass `cur` (stay) or `cross(cur)` (enter the callee's realm) as the first argument"],"fixes":[{"title":"enter the callee's realm with `cross(cur)`","applicability":"maybe-incorrect","edits":[{"span":{"file":"alpha/alpha.gno","line":10,"col":11,"end_line":10,"end_col":11},"new_text":"cross(cur), "}]}],"doc_url":"https://github.com/gnolang/gno/blob/master/docs/resources/gno-interrealm.md#realm-context-rules"}
```

### Fix safety

| `applicability` | Meaning |
|---|---|
| `machine-applicable` | Safe to apply without looking, e.g. deleting an unused import. |
| `maybe-incorrect` | A guess at intent; review before applying. `cross(cur)` vs `cur` decides whose realm the callee runs in, so it is never applied blindly. |

## `gno explain`

`gno explain` lists every code; `gno explain CODE` prints what the rule is,
a wrong and a right example, and a link:

```
$ gno explain GNO2009
GNO2009: cur-call into another realm

Passing `cur` keeps the caller's identity, which is only allowed for crossing functions of the caller's own realm. Calling another realm's crossing function must enter that realm.

Wrong:

    other.Set(cur, 1)

Right:

    other.Set(cross(cur), 1)

Fix: write `cross(cur)` to enter the other realm
See: https://github.com/gnolang/gno/blob/master/docs/resources/gno-interrealm.md#realm-context-rules
```

## Codes

| Code | Title |
|---|---|
| GNO1001 | import is not used |
| GNO2001 | crossing function declared outside a realm |
| GNO2002 | misplaced .origin |
| GNO2003 | cross() takes exactly one argument |
| GNO2004 | cross() argument is not a plain name |
| GNO2005 | cross() used outside a crossing call |
| GNO2006 | crossing() is reserved |
| GNO2007 | crossing call without a realm argument |
| GNO2008 | bad first argument to a crossing function |
| GNO2009 | cur-call into another realm |
| GNO2010 | only the enclosing cur may be passed |
| GNO2011 | deferred crossing call |
| GNO2012 | address of cur |
| GNO2013 | realm parameter not named cur |
| GNO2014 | cur used for a later realm parameter |
| GNO2015 | reassigning cur |
| GNO2016 | cur declared where it is not a crossing parameter |
| GNO2017 | realm value stored |
| GNO2018 | write to a readonly tainted value |
| GNO2019 | readonly value converted |
| GNO2020 | stale or foreign realm value |
| GNO2021 | cross-call of a non-crossing function |
| GNO2022 | private realm value stored elsewhere |

Problems without a code yet still print in every format, with no `code`
field in json and the old kind (e.g. `gnoPreprocessError`) in human output.

## Numbering

- `GNO1xxx`: general errors, mostly from the Go type checker.
- `GNO2xxx`: interrealm rules (see [the interrealm spec](gno-interrealm.md)).
- A new code takes the next free number in its group. A code is never
  renumbered, reused, or given a new meaning; a retired code stays reserved.

## Adding a code

Codes live in `gnovm/cmd/gno/codes.go`. A code is matched from the message
text, so the VM is not changed. Add one entry:

```go
{
	Code:    "GNO2023",
	Title:   "one line for `gno explain`",
	Text:    "what is wrong and why",
	Wrong:   "a short snippet that triggers it",
	Right:   "the same snippet, fixed",
	Help:    "what to do",
	Anchor:  "heading-in-gno-interrealm-md", // optional
	match:   regexp.MustCompile(`^start of the message`),
	Literal: "fixed part of the message", // "" if not from gnovm/pkg/gnolang
},
```

Then add a sample message to `refusalSamples` in `codes_test.go`. The tests
check that every code has a sample, that each sample matches exactly one
code, and that each `Literal` still appears in the VM source, so rewording a
refusal in the VM fails the test until the table is updated.

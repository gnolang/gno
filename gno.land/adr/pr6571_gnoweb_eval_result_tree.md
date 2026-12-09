# ADR: Show the action page's eval result as the state explorer's tree

## Context

The action page's expression evaluator (`$help`, `controller-action-eval.ts`)
posts to `/_/api/eval`, which answers with `vm/qeval`'s text, such as
`(&(struct{("g1…" .uverse.address),("test1" string),(false bool)} gno.land/r/sys/users.UserData) *gno.land/r/sys/users.UserData)`.
A struct, slice or pointer is hard to read that way, and nothing in it links
to the stored objects it refers to.

The node also answers `vm/qeval_json`, the results as amino JSON in which a
stored object is a `RefValue` carrying its ObjectID, the shape the state
explorer (`feature/state`) already decodes and renders from `vm/qobject_json`.

## Decision

1. `/_/api/eval` takes an optional `"format": "tree"`. gnoweb then queries
   `vm/qeval_json` (new `ClientAdapter.PublicEvalJSON`, with the reader-eval
   slots and logging of `PublicEval`), renders it with `state.EvalTree`, and
   answers `{"html": …}`. Without the field the endpoint is unchanged, so the
   action function cards and the playground, which read the text, keep it.
2. Decoding happens on the server, with the explorer's walker and its
   `state/nodes` template, rather than in the browser, which would need the
   walker ported to TypeScript.
3. A stored value's row expands like in the explorer, by loading
   `?state&frag=node` for its ObjectID. The explorer loads that fragment
   through htmx; the action page does not load htmx, which would process
   every `hx-*` attribute on the page, so `controller-action-eval.ts` fetches
   it itself on the row's first `toggle`, same-origin only, with the
   `HX-Request` header the fragment handler keys its errors on.
4. A string result is shown up to `maxEvalResultBytes` (64 KiB), like the
   text result, instead of being cut at the 256 bytes the explorer allows a
   field: `Render("")`, the input's placeholder, would otherwise be cut.
5. The answer falls back to text, from a second query, when the JSON does not
   decode (a node newer than gnoweb) or the tree exceeds `maxEvalTreeBytes`
   (256 KiB; its markup repeats each value), where rendering stops. The
   format is part of the cache key. With answers of up to 256 KiB, the 256-entry cache's bound grows
   from 32 MiB to 80 MiB, counting each key's expression of up to 64 KiB.
6. Two walker gaps that eval results hit far more often than stored state
   are fixed for both: a declared string type such as `address`, which comes
   as a `RefType`, showed `<gnolang.StringValue>`; a pointer whose target is
   held inline in a `HeapItemValue` base (`&T{}` that was never stored)
   showed `nil`. The latter reuses `pointedTo`, as stored pointers do.

History entries keep the tree, collapsed, parsed again from the answer rather
than cloned from the result: a clone made after the page's MutationObserver
started the result's copy buttons would carry their started marks, and none
would start on it.

## Alternatives considered

- **A separate `/_/api/eval_json` endpoint.** Rejected: almost all of the
  handler is the method, content-type, `Sec-Fetch-Site` and size checks, the
  rate limit, the cache and the in-flight cap, which would be duplicated or
  factored into the same handler with a switch.
- **Answer raw `qeval_json` and decode in the browser.** Rejected: it needs
  the walker in TypeScript, kept in step with the Go one.
- **Mount the state controller on each result for htmx.** Rejected:
  `BaseController` never calls `disconnect`, so each eval would leave a
  document listener behind, and htmx would process the whole page.
- **Query both `qeval` and `qeval_json` every time.** Rejected: two node
  queries per eval; the text is only needed as a fallback.

## Consequences

- The eval box shows a tree for every result; the text form remains for
  errors, empty results and fallbacks.
- An inline struct (never stored) shows its fields by position, as the text
  form does: its type comes as a `RefType`, and field names would take a
  `vm/qtype_json` query per result. A stored struct gets them on expansion,
  through `&tid=`.
- A function card's Eval button sends its expression to the evaluator, which
  asks for a tree, so the card's text preview no longer answers it from the
  cache: one more node query per click. A fallback does not use or fill the
  text cache either.
- A declared number or bool type also comes as a `RefType`, and the walker
  cannot tell its kind from its bytes: such a value (a `time.Duration`, a
  `type Status int`) still shows `<zero>`, in the explorer and here. Telling
  it would take a `vm/qtype_json` query per type.
- `feature/playground` now imports `feature/state`.
- The state explorer itself now shows addresses and inline pointer targets.
- A stored pointer (e.g. `ResolveName("moul")` → `*UserData`) needs two expands
  before its fields show, where the `qeval` text had them inline. Could be
  improved in a future PR.

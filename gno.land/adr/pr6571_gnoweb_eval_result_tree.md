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
4. Each string in a result is shown up to `maxEvalResultBytes` (64 KiB), like
   the text result, instead of being cut at the 256 bytes the explorer allows
   a field: `Render("")`, the input's placeholder, would otherwise be cut, and
   an inline value has nothing to expand to show the rest. The walker's decode
   helpers are methods of a `decoder` that carries the limit: `EvalTree`'s
   uses `maxString`, the explorer's keeps 256.
5. The answer falls back to text, from a second query, when the node has no
   `vm/qeval_json` (a node older than gnoweb) or will not send it (a result
   too large or nested too deep for its export), or when the tree cannot be
   shown: the JSON does not decode (a node newer than gnoweb), a result of a
   declared type comes with no `V` to read, or a result holds a nonzero such
   value (see Consequences), or the tree exceeds `maxEvalTreeBytes` (256 KiB;
   its markup repeats each value), where rendering stops. The format is part
   of the cache key. With answers of up to 256 KiB, the 256-entry cache's
   bound grows from 32 MiB to 80 MiB, counting each key's expression of up to
   64 KiB.
6. Three walker gaps that eval results hit far more often than stored state
   are fixed for both: a declared string type such as `address`, which comes
   as a `RefType`, showed `<gnolang.StringValue>`, and `address` was labeled
   `.uverse.address`; a pointer whose target is held inline in a
   `HeapItemValue` base (`&T{}` that was never stored) showed `nil`; a byte
   array or slice, such as a hash or a key, showed only its length. The
   pointer reuses `pointedTo`, as stored pointers do. Bytes show in hex like
   the text form, `0x616263`, up to 128 bytes.
7. A tree copies one row to a line. A row is a flex box, and Chrome copies
   each item of a flex box on its own line, so `result : string = "hello"`
   came out as five lines. On a `copy` whose selection covers a tree row,
   `copyTree` (`utils.ts`), used by the evaluator and the state explorer,
   adds `.is-copying`, which lays the rows out as text, reads
   `getSelection().toString()`, which lays the page out first, and removes
   the class before anything is painted. `_nodes.html` puts a space between
   `=` and the value and before the `closure` tag: flex ignores it, the
   copied text needs it.
8. The state explorer's listeners never ran, so it remembered no open
   branch and did not apply open branches or doc comments to the fragments
   htmx loads: `onToggle` and `onAfterSwap` were arrow-function class
   fields, which are set only after `BaseController`'s constructor has run
   `connect`, so `connect` registered `undefined`. They are now methods
   that `connect` binds. `toggle`, which does not bubble, is now caught in
   the capture phase, and `docIndex`, which its `= {}` initializer cleared
   after `connect` had loaded it, is now set in `loadDocIndex`.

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
- **Lay out a tree row as text instead of flex.** Rejected: a long value
  would wrap back under the row's name rather than in its own column, and
  the Inspect link would no longer sit at the row's end.
- **Build the copied text in TypeScript.** Rejected: it would repeat the
  browser's handling of partial selections and hidden elements, which
  `toString` already does.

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
- A fallback's text query gets its own `Timeout`, not what the tree's query
  left: its answer reaches the cache even when the reader who asked timed
  out, and an eval can hold its in-flight slot for two timeouts.
- A declared number or bool type also comes as a `RefType`, with no `V`, and
  the walker cannot tell its kind from its bytes: such a value (a
  `time.Duration`, a `type Status int`) still shows `<zero>` in the
  explorer. Here a result of such a type, zero or not, such as
  `ProposalID(5)`, falls back to text, and so does a result holding a
  nonzero one, such as `[]ProposalID{5}`; only a zero one inside a result,
  whose bytes are all zero, still shows `<zero>`. Telling its kind would
  take a `vm/qtype_json` query per type.
- `feature/playground` now imports `feature/state`.
- The state explorer itself now shows addresses and inline pointer targets.
- A stored pointer (e.g. `ResolveName("moul")` → `*UserData`) needs two expands
  before its fields show, where the `qeval` text had them inline. Could be
  improved in a future PR.
- A copy that covers a tree row puts only plain text on the clipboard,
  without the HTML a rich-text paste would keep. A row's hidden object ID
  and its "Inspect →" are copied, as before.
- The state explorer's tree now reopens the branches a reader left open, on
  load and in fragments htmx loads, and scrolls to an `#anchor` inside such
  a fragment once it loads.

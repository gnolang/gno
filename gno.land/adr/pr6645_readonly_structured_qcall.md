# Structured read-only function calls

## Context

Reading a public function's result used to require `vm/qeval`. The client
escaped each argument into a Gno expression, and the node parsed and
preprocessed that expression with access to every symbol in the package,
private ones included. An operator who wanted to serve these simple reads
therefore had to allow arbitrary expression evaluation. The only alternative
was turning code execution off, which also took page rendering down.

## Decision

Add `vm/qcall` and `vm/qcall_json`. A request names a package, an exported
function and its string arguments, so the client never writes Gno source and
the node never parses any. The callable surface is the set of functions
declared in non-internal realms and pure packages. Arguments follow the same
conversion rules as `MsgCall`, and crossing calls enter from an empty package
like `MsgCall`, so the callee sees the origin as its caller. An optional
address simulates that origin. It is unauthenticated and carries no funds.
Writes are discarded, and the call runs under the same deadline, gas,
allocation and response limits as expression queries.

Errors are typed so clients can branch without reading logs. A bad request,
including an argument that does not convert, is an `InvalidExprError`. A
missing function is a `FuncNotDeclaredError`. A panic in the called code stays
a `StringError`. The full contract is in `docs/builders/query-state-api.md`.

`vm/qrender` uses the same dispatch, but it renders pages rather than
exposing a call API. It keeps the path parameters the old `Render(%q)`
expression accepted (a string, named string or empty interface) and internal
paths. Like `qcall`, it only calls a declared function, so a function-valued
`var Render` no longer renders. A `Render` that is missing or cannot take one
path returns `NoRenderDeclError`, and gnoweb shows the directory.

With structured calls available, `rpc.allow_eval_queries = false` turns off
expression queries alone, leaving calls and rendering available under the
existing `rpc.allow_code_execution` switch.

## Alternatives

- Building an escaped call expression on the client keeps the parsing cost
  and the access to private symbols.
- Routing queries through the transaction dispatcher would change the gas
  accounting that past blocks replay with.
- Accepting interface arguments in `qcall` would tie the `[]string` argument
  format to one interpretation and let queries accept calls `MsgCall` rejects.

## Consequences

Clients move to structured calls where they can. gnoweb's user lookup and the
CLA helper fall back to `vm/qeval` only when a node predates `qcall` or a
realm lacks the new getters. A caller address shows a result from any
identity, so realm authors must keep secrets out of query results. Simulation
timing and policy are left to a separate change.

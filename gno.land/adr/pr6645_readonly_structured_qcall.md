# Structured read-only function calls and RPC execution policies

## Context

A client that knows the function and arguments previously had to assemble a
Gno expression to query a non-crossing function. Evaluating that expression
also permitted access to private symbols. Operators could disable code
execution, but that disabled page rendering and wallet gas estimates too.

## Decision

Expose `vm/qcall` and `vm/qcall_json` for exported functions in public realms
and pure packages. Check the declaration kind in the active package before
loading the function. Convert string arguments under the query allocator and
enter the VM at `OpPrecall`. Crossing calls start from an empty package like
`MsgCall` so the stack walk and `cur.Previous()` agree on the caller.
The VM packs variadic arguments and installs the crossing realm. The call
expression exists for traces. No caller text is parsed as Gno source.
`vm/qrender` uses the same dispatch with a single string result.

Use the same disposable store, deadline, gas, allocation and response limits
as expression queries. The optional canonical address supplies a simulated
origin without authentication or funds. A caller can observe a return value
under any identity. Realm authors must keep secrets out of query results.

Keep the [RPC transport contract](../../tm2/adr/pr6413_rpc_allow_code_execution.md).
The master switch has priority. Independently, operators can disable expression
queries or choose a simulation policy. For `no_code`, gnoland reuses the
signature policy's classification, including package activation. For `none`,
the node refuses the path before decoding the transaction. Simulation gas
meters check the node's deadline even after the ante handler replaces them.

## Alternatives

Building an escaped call expression would retain parsing and preprocessing
costs. Changing the transaction dispatcher would also affect historical gas
accounting. Disabling every simulation would prevent ordinary wallet estimates.

## Consequences

Existing nodes keep permissive RPC defaults. A slow simulation may now stop
at the configured timeout. The node reports that timeout as an ABCI query
error so clients like `gpao` can fall back to configured gas. A transaction
that ran and failed still returns its verdict in the simulation result.
Successful `no_code` requests decode twice, once for
classification and once in the transaction pipeline. CheckTx and DeliverTx
keep their existing gas meters. The CLA helper prefers public getters. Only a missing
endpoint or getter triggers a `vm/qeval` lookup of the legacy field. If eval
is disabled, older realms still need the getters to display signing details.

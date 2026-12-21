# ADR: Let new builtins be shadowed

## Status

Proposed.

## Context

Since #1793 (issue #1779), preprocessing refuses to shadow a builtin
identifier: a package-level declaration, an import name or a `var`/`:=`
definition named `len`, `int` or `realm` stops it with
`builtin identifiers cannot be shadowed`. Parameters, results, receivers and
range variables were never checked there (#6181). The reason was readability
and security: a reader assumes they know what a builtin name means.

Since #6208 the deploy gate (`checkDeclNames`) refuses every builtin name at
every binding site, for `addpkg`, `run` and `enable`. It does not run when a
node loads a package already on chain; preprocessing does.

The issue named the cost: every new builtin is a breaking change. Code that
already declares or imports the new name stops compiling, and on a running
chain that code is deployed and cannot change. Every node re-preprocesses every
stored package at boot, so such a package panics the node at startup.

#6387 adds `int256` and `uint256`. On `gnoland-1`,
`gno.land/p/onbloc/int256/v0` imports `gno.land/p/onbloc/uint256/v0` without an
alias, which names the import `uint256`: a binary with #6387 would refuse it at
boot. The core team agreed to lift the restriction for new builtins only.

## Decision

The builtins that exist today are listed in `protectedUverseNames`, and only
they cannot be shadowed in preprocessing. A builtin added later can be: a
package-level declaration, import name, local definition or parameter with its
name takes precedence in its scope, as Go's predeclared identifiers do.

- This is for packages already stored. The deploy gate still refuses every
  builtin name, new ones included, so a new deployment cannot shadow a new
  builtin; test files, filetests, `vm/qeval` and `gno run`, which the gate
  does not check, can.
- The list is frozen: nothing is ever added to it. A new builtin is
  shadowable by default, so adding one never needs to remember an opt-in.
- The two checks that refuse the declaration change (`predefineRecursively2`
  for declarations and imports, and local definitions in the name-path pass).
- Name paths are resolved through the block chain before the uverse, but
  dependency ordering was not: `findUndefinedAny` and the type predefinition
  took any uverse name as defined, so a use placed before the package's own
  declaration bound to the builtin. Both now ask `isUverseNameFrom`, which
  lets a package-level declaration win wherever the use is, and a local one
  from its declaration on, as in Go. Protected names take the old path.
- The uverse itself is exempt: it defines its native builtins by running
  their declarations through the same preprocessing (`DefineNative`), so
  `predefineRecursively2` skips the check for declarations into the uverse.

On master the behavior is unchanged: every builtin is in the list.

## Alternatives considered

- **Mark each new builtin as shadowable when it is defined.** Same effect
  for the builtins it marks, but every new builtin must remember the opt-in,
  and forgetting it is the breaking change this ADR removes.
- **Lift the restriction for every builtin.** Simpler, but reverses #1779's
  decision for the builtins it was made for, which the core team did not
  agree to.
- **Rename the new builtins** to names nothing uses. Every new builtin would
  need a search of every deployed package first, and the name space shrinks
  with each one.
- **Rewrite the deployed packages.** Not possible on a running chain without
  a genesis replay.

## Consequences

- A new builtin can be shadowed, so where a package shadows it, its name
  means something else in that scope. The readability concern of #1779
  applies to new builtins as it does to Go's.
- The VM is only half of it for a builtin that is also a type: the Go type
  checker sees Gno's builtins as declarations in a file injected into every
  package (`makeGnoBuiltins`), at package scope, where a file-scope import of
  the same name is a redeclaration. A new builtin type must be declared there
  so that an import can shadow it, which is #6387's to do.

## Tests

`TestShadowNewBuiltin` registers a builtin outside the protected list and
checks that an import alias, a package-level declaration, a local definition
and a parameter can use its name, that it still works where not shadowed, and
that `len` stays protected. `TestShadowNewBuiltinUseBeforeDecl` checks that a
package-level declaration wins over the builtin when the use comes first (var,
const, type, struct field, array type, method), and that a local definition
shadows only from its declaration on. `TestProtectedUverseNames` pins the
protected names as exactly the uverse names a source can spell, minus the
test's builtin. The existing `iota_identifier*` filetests pin the protected
cases.

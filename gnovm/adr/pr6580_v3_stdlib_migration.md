# ADR: Checker rules the stdlib's move to gno 0.10 needs

## Context

Moving the standard library to `gno = "0.10"` (survey: 992 refusals in 27
packages) hit three rules that refuse ordinary Go shapes the stdlib cannot
drop without breaking its Go API, and one test-loader bug:

- (a) `sort.IsSorted(sort.IntSlice(x))`: `IntSlice.Swap` has a `mut`
  receiver, so the plain `sort.Interface` refused the value.
- (b) `binary.ByteOrder.PutUint16(b mut []byte, v uint16)`, `io.ReaderAt`,
  `cipher.Block`: a plain interface method could not be called with `mut` data.
- (c) `math/rand`'s `globalRand` advances on every call, after init.
- (d) the test loader ignored a stdlib's `gnomod.toml`, so a stdlib marked
  `0.10` was checked as `0.9` in tests (the keeper reads it).

All four only loosen the `0.10` checker or fix the loader. A `0.9` package
is never checked, so stored `0.9` code runs as before; the run-time additions
((a)-(a4)) apply only to receivers that are `mut` or have `mut` fields (`0.10`).

## Decision

**(a) A plain interface may hold a value whose type has `mut`-receiver
methods.** The conversion is allowed; a call through the plain interface
runs read-only (`plainIfaceMutCall`, D1), so a write by such a method is
refused when it happens. Calls through `mut I` are unchanged.
- (a2) A method value taken through a plain interface (`f := i.Swap`) runs
  read-only too (`plainIfaceMutValue`). Without it the conversion would let
  `f(0, 1)` write a read-only operand. A `mut I` method value is scoped and
  never stored, so a stored lazy bind is always a plain one: warm and cold
  nodes agree.
- (a3) A method reached through an embedded interface field not typed `mut`
  (`type reverse struct{ Interface }`) is a plain-interface call too, even
  when the outer value is held as `mut I`; `0.9` code embedding it keeps
  `0.9`'s rules in a `0.9` realm (`resolveLazyBound`).
- (a4) A value receiver with `mut` fields carries write as a `mut` receiver
  does (`ATTR_V3_MUT_RECV`, D3): (a)-(a3) apply to it whatever package
  declares it. Write through a direct call or `mut I`.
- Why sound: holding the interface grants nothing; every write still needs a
  writable stretch, and a read-only stretch writes only objects it allocated.

**(b) A plain interface method may take `mut` data parameters.** The caller
passes its own writable data (the ordinary argument check applies); the
receiver stays read-only. A parameter that is a realm, a non-lent scoped
value, or a func taking `mut` still needs `mut I` (D5 unchanged). A plain
interface whose methods take `mut` is not itself a `mut` type, so an exported
realm function may take one (`func Encode(bo binary.ByteOrder)`).
- Who can implement it: Law B1 refuses an exported-name method with a `mut`
  parameter in any realm, and an unexported interface method is implemented
  only in its own package. So the code that receives the data is either
  library code (no authority of its own: read-only receiver and post-init
  globals, crossing arguments lose `mut`), the caller's own realm, or `0.9`
  realm code, which runs read-only when entered without crossing. A stored
  closure (`fn_esc`) cannot take `mut`, so a library cannot pass the data on
  writable. The caller's `mut` data thus never reaches another realm's code
  with write access.
- An own-realm call through a plain interface to a method whose receiver
  carries no write keeps the caller's mode, as a `mut I` call does; one whose
  receiver carries write (a4) stays read-only there.

**(c) A standard library may write its own package variables after init.**
In a `0.10` stdlib (`IsStdlib`) a post-init function reads its globals with
their declared type and may assign them. A `/p/` package keeps the
read-only rule. Why sound: the run time already lets stdlib code write its
own objects (`isReadonlyCheck`, `isExternalRealmCheck`), stdlib state is not
a realm's, and stdlib code is reviewed with the chain. Closures stored by a
stdlib (`fn_esc`) still run read-only.

**(d) `loadStdlib` reads `gnomod.toml`** with the `.gno` files; an overlay
in `tests/stdlibs` wins if it has one.

## Alternatives rejected

- **Split read/write interfaces** (`sort.Reader` + `sort.Interface`,
  `ByteOrderReader`): breaks Go compatibility of the stdlib API and every
  caller written against it.
- **`mut` on every holder** (`IsSorted(data mut Interface)`): a write
  ticket just to read; callers holding read-only data could not call it,
  and the mark spreads to every signature on the path.
- **API change for `math/rand`** (explicit `*Rand` everywhere, no global):
  breaks the Go API and every `rand.Intn` caller.

## Consequences

- Fixtures that pinned the old refusals now pin the run-time refusal
  (`v3_iface_mut_recv_ro`, `v3_iface_hides_mut_param_refused`,
  `v3_typeswitch_iface_mut_*`, `v3_assert_iface_mut_recv_{ro,ok}`, `v3_iface_cb_mut_recv_refused`, `v3_keep_stranger_iface_refused`,
  `v3_iface_embed_method_2`) or run (`v3_iface_mut_param_call`, `v3_fg_rva`, `v3_fg_lib3`).
- Tests: `TestV3StdlibPlainIface*`, `TestV3StdlibGlobalWriteUserPkgRefused`,
  `v3_stdlib_global_write.gno`, `v3_valrecv_iface_mut_refused.gno`,
  `v3_plain_iface_bytereader_ro.gno`, `TestLoadStdlibReadsGnomod`.
- Rule for migrating a package: an interface whose methods change the
  receiver (readers, writers, hashes, random sources, ciphers) is always taken
  as `mut I`; plain `I` is for read-only use (`Len`/`Less`, `IsSorted`). A
  wrong choice compiles and fails at run time (the refusal names the method
  and interface), so a package's tests must use `0.10` implementations.
- Rule for stdlib authors (run time, also with `0.9` stdlibs): keep state in
  objects made at init and change them in place; an object made after init
  (a `Seed` that replaces `globalRand`, a cache, a pool) cannot be written by
  a later read-only `0.10` caller, so that call fails. No stdlib does this today.

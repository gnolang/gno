# An OriginSend banker carries a pin the store refuses

## Context

A `BankerTypeOriginSend` banker may spend only the coins sent with one
message (the envelope). `pr6062_originsend_banker_lifetime.md` stopped a
kept banker from spending later envelopes by giving it a `realm` field:
the persistence walk refuses realm values, so keeping one aborts the tx.

Under the v3 rules (`interrealm_v3_static.md`) a type that holds a `realm`
cannot escape its call frame (§3.2, `Esc` in §6.1): it cannot be returned
or converted to an interface. `NewBanker` could then not return a
`Banker`, nor could the treasury in `r/gov/dao/treasury/v0` keep its
RealmSend one. That blocks moving the stdlib to v3.

## Decision

1. The field becomes `pin any`. `NewBanker` sets it only for OriginSend,
   to a new native's result: `bankerPin` returns `NewPin`, a pointer to a
   fresh heap item of `gPinType` (`uverse.go`), which Gno cannot name.
2. The persistence walk (`saveUnsavedObjectRecursively`) refuses that heap
   item in `refusePersistHIV`, beside the realm refusal, with
   `errPersistPin`: "cannot persist pinned value: it may not be kept in
   realm state".
3. `gPinType` and its pointer type join the uverse seal roots; no uverse
   name reaches them, and unsealed they race on first `TypeID()`.
4. The rest is unchanged: the fail-closed `pin == nil` check in
   `SendCoins`, and the recipient check and envelope cap in
   `X_bankerSendCoins`.

`any` does not make a type scoped, so `banker` and its holders stay
ordinary types. A nil `any` encodes like the old nil `realm`, so the other
banker types store exactly as before.

## Behaviour against the base, and tests

Base and head accept and refuse the same shapes, the error text aside;
`banker_originsend_lifetime.txtar` passes on both. Each shape reads the
envelope first, so only this rule can fail it.

- Keeping the banker in a global, in two globals, or in a delegate realm
  aborts the tx at the crossing return that finalizes that realm
  (`maybeFinalize`). In SHAPE 3 the delegate keeps it, then a call to
  `Done`, which panics "reached Done", follows; the tx fails with the
  refusal, so the refusal fired when the keeping call returned.
- A Gno `recover()` cannot swallow the refusal: `runOnce` re-raises every
  panic that is not a Gno exception (SHAPE 5).
- Handing the banker to another realm to spend within the message works
  (POSITIVE 3).
- Each pin is new per call, so what the walk records on it before the
  refusal dies with the tx; the shared origin realm has to be skipped.
- One difference: two OriginSend bankers built separately now compare
  unequal and are distinct map keys, since each holds its own pin; copies
  of one banker stay equal. Harmless: the cap is per message
  (`OriginSendSpent`), and no code in the repo compares bankers.

Also `TestNewPin` (two allocations; the store's refusal),
`TestSealUversePin` (seal roots), `zrealm_banker_pin_persist.gno` (a kept
banker in a filetest) and `BenchmarkNative_Banker_Pin` (the gas row).

Mutation checks: dropping the refusal, the `bankerPin` call, or the
native's result each fails the txtar; dropping either allocation fails
`TestNewPin`; dropping the seal roots fails `TestSealUversePin`. Dropping
the `pin == nil` check fails nothing: it is unreachable defense in depth,
as the `rlm == nil` check was.

## Consensus impact

- The stdlib source changes, so the app hash moves
  (`apphash_crossrealm38_test.go`, bisected to `banker.gno`).
- Gas, head minus base, measured by txtar: a tx that loads `chain/banker`
  pays +504 once (a larger package); its first OriginSend `NewBanker`
  pays +2186 more, each later one +718. The native's row is 63; `NewPin`
  charges a pointer and a heap item, as `new(bool)` does. Other banker
  types pay nothing per banker.
- `GasUsed` is not hashed into the block results, but a gas shift changes
  which txs run out of gas.
- The refusal text changes from "cannot persist realm value: ..." to
  "cannot persist pinned value: ...". A VM panic's text is stored in
  `ABCIResult.Error`, which is hashed into the block results.
- A banker's printed form under `ufmt` `%v` is unchanged.
- So this lands only with a new genesis or a hard-fork migration; a
  running chain keeps its stored stdlib. No stored banker needs rewriting:
  no OriginSend banker could be stored, and the others hold a nil field.

## Alternatives rejected

- Record the message's ID in the banker and check it on send: a delegate
  that keeps the banker can still spend it later in the same message, and
  identical genesis txs share an ID.
- Keep the `realm` field: the banker cannot escape under v3.
- Box a `realm` in `any`: v3 refuses that conversion (§3.2), and no heap
  object may hold a realm (§7.1).
- Special-case the banker type in the walk: the store would know one
  stdlib type.
- A separate constructor returning a scoped banker: Law B2 (§4) forbids
  passing a scoped value to another realm, the use this type exists for.
- Let a kept banker commit and refuse it on use: needs a per-message
  identity, with the first alternative's problems.
- A revocation flag: new state every execution context must keep in step.

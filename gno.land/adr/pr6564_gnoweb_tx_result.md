# ADR: Show a call's transaction result on its `$help` card

## Status

Proposed.

## Context

`$help` hands a reader a gnokey command to copy, or an Execute link that a
wallet such as Adena intercepts. Once the transaction is sent, the page says
nothing more: a member who voted on a GovDAO proposal from `r/gov/dao$help`
had no sign on the page that the vote went through. gnokey prints a result in
the terminal, and a wallet in its popup, but the page is where the reader
started, and the only place that knows which function they meant to call.

gnoweb already talks to a tx-indexer when `-indexer-url` is set (#6411), and
the indexer records every transaction with its outcome: `success`,
`gas_used`, `gas_fee`, and `response.error`, the chain's one-line reason for
a failure ("out of gas error", a realm's panic message).

## Decision

### Read the chain, not the signer

The card follows the transaction through the indexer, so every signer works
the same way: gnokey in fast or secure mode, Adena, a mobile wallet, a script.
No wallet API is involved, and nothing changes for a deployment without an
indexer: the block is not served and nothing asks.

Adena takes the Execute form's `submit` event in the capture phase and
cancels it (`form-submit-interceptor.ts`), after the button's `click`, which
starts the watch, has run. Without a wallet, Execute opens the function's
link as before, and the watch it started ends with the page.

### One endpoint, three questions

`POST /_/api/tx-result`, registered only when gnoweb has an indexer, with a
JSON body as `/_/api/eval` takes: a cross-site request needs a preflight
gnoweb never approves, and the reader's address stays out of URLs and access
logs.

| Body | Answer |
|---|---|
| `{}` | `{height}`: the higher of the node's last committed block and the indexer's tip |
| `caller`, `path`, `func`, `after` | the caller's first call to that function in the 1000 blocks above `after`, or in the indexer's last 1000 for a watch kept open longer, or `{}` |
| `hash`, `path`, `func` | that transaction, `{}`, or a 422 if it does not call that function |

A found transaction is `{hash, height, success, gas_used, fee}`, plus
`error`, cut to 512 bytes, when it failed. A failure's reason is
`response.error`; for a panic the node recovered outside the VM, such as an
argument that does not parse, that is only "internal error", and the reason
is the first line of `response.log` instead. The rest of the log, a stack
trace naming the node's file paths, never leaves gnoweb.

### A watch starts at the chain's height when the reader acts

Copying the command or clicking Execute reads the chain's height: the higher
of gnoweb's node and the indexer, and of the last result the card showed.
Each is at or below the block the reader's next call lands in, and the
highest leaves out the most of the calls made before. The indexer's tip
alone would not do: it lags and is cached, so a call made a moment before
could sit above it and be shown as the answer to the next one. gnoweb's node
alone would not either: the reader's wallet may broadcast through a node
ahead of it.

If that read fails, it is made again when the watch starts. Read late, the
height can only make the watch miss the call, never show an earlier one.
Both reads give up after a few seconds, and the card shows that it is
waiting from the click on, so a slow node never leaves the previous result
standing for the new call.

The card asks every 5 seconds for two minutes, then every 30 seconds up to
ten: Full Security's steps (query, edit, sign, broadcast) can take longer
than two minutes. After that it says the call is not in a block yet, and
that a transaction gnokey reported as refused never reaches one. If no
request was answered for two minutes, it says at once that the result cannot
be checked right now, so a reader is never told nothing was sent when
nothing could be asked. Either way it offers to check again from the same
start, for the address in Key / Address at that moment.

Once in a block, the result is the card's own alert, the one a link asking
for coins shows, with the same classes, title and padding, in the success
or the caution colours, so the outcome reads at a glance. The states before
it stay in a neutral box.

### The caller is the Key / Address field

The header's Key / Address field already holds the reader's address or key
name for the printed commands, and keeps it across visits. A watch needs a
`g1` address, its checksum checked as the omnibar does: with a key name, the
card asks for an address or the TX HASH gnokey printed, in one field. An
address entered there goes to the Key / Address field, so the commands and
later visits use it, and the watch starts from the height read when the
reader copied.

### Bounds

- The call query is narrow: one message type, caller, package, function,
  and a 1000-block band above the start, which is what bounds a tx-indexer
  query whatever start a request names. A band past the indexer's element
  cap still answers from its first page, which holds the earliest calls.
- At most 4 of the endpoint's queries run at once, of the indexer client's
  16; a request finding none free gets a 503, which a watch takes as "not
  yet". A crowd watching a vote then waits a little longer, and search keeps
  its slots. One client polling at the edge's per-IP rate can fill them
  too: that slows every watch, never search or pages.
- The call query does not feed the indexer client's breaker: anyone can pack
  a failing transaction with matching messages to make the answer large, and
  that must not close the indexer to every reader.
- A rate-limit bucket of its own, at the search rate.
- Inputs are checked before the indexer is asked: a bech32 address and a
  base64 SHA-256 hash; the 1 KiB body bounds the rest. Values reach GraphQL
  only through `gqlString`.
- A request the reader dropped (Stop, a new copy, a closed tab) is not
  logged as an outage.
- The page writes every value with `textContent` and builds the one link
  from an encoded hash.

### Accessibility

Each state is said by a `role="status"` line kept outside the hidden block,
so the first one is heard too. When a state change hides the control the
reader was on, the focus moves to the new state's control, or back to the
command's copy button on Stop.

## Alternatives considered

- **Ask the wallet.** Adena returns a result to the page that called it, and
  #5970 builds the transport for external wallets. It covers no gnokey user,
  and a page that opened a link has no promise to await. Reading the chain
  covers both; a wallet result can fill the same block later.
- **Poll the node instead of the indexer.** tm2's `tx_search` depends on the
  node's own indexing, which public nodes do not promise, and cannot filter
  on a MsgCall's caller and function.
- **Hash only.** Precise, but the reader has to copy a second thing back from
  the terminal. It stays as the fallback.
- **Match the call's arguments too.** It would tell two votes apart without a
  start height, but the arguments a wallet or gnokey sends are not
  byte-for-byte what the card shows, and a mismatch would never be found.

## Consequences

- A call card with an indexer gains a Transaction block after Copy or
  Execute. Read-only functions, which send no transaction, are unchanged.
- `ClientAdapter` gains `LatestHeight`.
- The copy button of `ui/command` carries the `watch` target, which only a
  card with a Transaction block listens to; the `<gno-form exec>` goldens
  change by that attribute.
- The omnibar's address check moved to `utils.ts`, shared with the card.
- The omnibar takes `tx:` values starting with `//`: one base64 hash in
  4096 does, and the card links to `tx:<hash>`.
- The Key / Address field keeps working when site storage is blocked, and
  analytics no longer counts the card's own field as an execution.
- The `[hidden]` rule of `03-generic.css` does not survive the CSS build
  (purgecss drops it), so the block's states hide through their own rule, as
  the evaluator's do.
- An indexer that lags shows the result later, never a wrong one. A call
  still in flight when the reader copies again can be taken for the next
  one: gnokey returns only once its call is committed, so this needs two
  sends at once.

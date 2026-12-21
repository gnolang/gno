# ADR: gnoweb indexer walk, a band that cannot answer ends it as a partial

## Context

Issue #6510. `recent` in `gno.land/pkg/gnoweb/indexer/queries.go`, behind
`account:`, `activity`, `deploys`, `content:` and `importers`, walks down from
the tip in height bands of 2,000, 16,000, 128,000 and 1,024,000 blocks until
it has its rows. tx-indexer v1.5.1 has no address index, so a band costs a
scan of every row in its range, matched or not, at about 50k rows/s
(gnolang/tx-indexer#254).

On gnoland1 the fourth band holds about 213k rows and takes 4.2 s, over the
client's 4 s request timeout. An address with fewer than 20 transactions in
the newest ~146,000 blocks reached it, the band timed out, and since the
bands above had found nothing, `recent` returned the raw error. The reader
saw "timed out" under account activity, and gnoweb logged `omnisearch:
resolver failed ... context deadline exceeded`. The 900 ms `minWindowBudget`
only refused a band when less than that was left, so a band needing 4 s
started with 2.5 s left in the omnibar, and with up to the full 4 s on the
page.

## Decision

- A band failing after at least one band answered ends the walk with the
  rows found so far, none included, as `ErrPartial` with the cause wrapped
  for the log. The bands above it were searched, so "searched the most
  recent blocks only" is true; "timed out" was not the answer. This applies
  to any error, not only a deadline: the band queries never feed the
  breaker, and whatever stopped this band, the newer ones still answered. A
  failing first band stays an error: nothing was searched, and the tip fetch
  and the breaker speak for the indexer's health.
- A band is not started when its predicted time exceeds what is left: the
  client's per-request timeout (none when it is 0) or the caller's
  deadline, whichever is earlier. The prediction is a fixed cost, the
  fastest round trip so far (latency, TLS), plus the last band's time above
  it, scaled by the growth in width (8) and doubled (`scanMargin`). The
  margin is there because the same band's scan took 0.35 s and 0.88 s in
  back-to-back runs on gnoland1, and the two mistakes do not cost the same:
  a band started in vain costs the indexer its whole scan and the reader the
  4 s timeout, a band skipped costs older rows behind an honest notice. A
  band capped by the indexer's element cap is predicted at the fixed cost
  alone: its time is the cap's, not the width's, and the walk must go on
  past it. This replaces the 900 ms floor.
- Copy and templates are unchanged: a partial already reads "Searched the
  most recent blocks only: older transactions may exist." on the page and in
  the omnibar JSON (`truncated`, `notice`), and a partial whose band failed
  is logged at warn as `omnisearch: partial answer`, not as a resolver
  failure. A partial stopped by the prediction is not logged.

## Alternatives considered

- Scaling the whole round trip by 8. It multiplies the fixed cost too: a far
  gnoweb with a 400 ms round trip and a 3 s budget searched one band of 2,000
  blocks.
- No margin. Measured on gnoland1 from a gnoweb 200 ms away, it predicted the
  fourth band at 3.0 to 3.6 s, under the 4 s timeout; the band then took
  3.7 s to over 4 s, and started in 4 of 5 page searches.
- The first band's round trip as the fixed cost: a wait for a slot on that
  band makes every later band look cheaper than it, and the prediction goes
  negative. A prediction from the last two bands is exact for a linear
  cost, but it scales the difference of two noisy times.
- Shrinking the last band to fit the budget. On gnoland1 that is about 560k
  blocks, about 4.8 times the coverage, for about 3 s of indexer CPU, aimed
  at the edge of the budget with a rough prediction. A follow-up.
- Sending `limit: need`. It helps busy addresses only: an address with no
  matches still scans the whole range (6.99 s measured with `limit: 20`). A
  follow-up.
- An address index in tx-indexer. The lasting fix, tracked in
  gnolang/tx-indexer#254, out of gnoweb's reach.

## Consequences

- Coverage for a quiet account on gnoland1: the search stops after the
  third band, about 146,000 blocks (about 6 days: block 2,002,213 was
  2026-12-03, the tip 2,148,200 on 2026-12-09), in about 1 s, and says so.
  Before, the fourth band (about 1.17M blocks, about 6 weeks) sometimes got
  through in about 5 s, and otherwise read "timed out" after 4.9 to 6 s
  while the indexer spent about 4 s for nothing. Indexer CPU per empty
  search drops from about 4.85 s to about 0.84 s, measured.
- A band whose predicted scan needs more than about half of the time left
  is skipped, even when it would have fit. A slow round trip on a narrow
  band is scaled by 16 too: from a gnoweb 200 ms away, one omnibar search on
  gnoland1 stopped after 18,000 blocks when the second band took 405 ms
  instead of about 240 ms. The notice says so, and an address index makes
  every band cheap enough to run.
- The prediction is linear in blocks, while the cost follows rows. A band
  much denser than the one before it can still overrun; it then ends the
  walk as a partial, and the indexer has paid for one scan nobody reads.
- A wait for a client slot counts in a band's time, so under load the walk
  sheds its widest bands.
- The walk's timing tests use `testing/synctest` with an in-process
  transport, so band durations are exact and do not depend on the machine.

# ADR: Package cards in gnoweb listings

## Status

Proposed.

## Context

A listing such as `/r/gnoland` showed one line per package: its path and four
links. Nothing said what a package does, so a reader who did not already know
the path had no reason to open it. The chain already holds most of what a
reader needs to choose: a package's doc comment, the functions it exposes, and
the block it was deployed in. With an indexer, gnoweb also knows how much each
realm is used, which `feature/chainmap` computes for the map since #6283.

Measured on gnoland-1 in November 2026, 22 of 30 realms picked at random carry
a doc comment, so a description from the doc comment covers most listings
without asking authors for anything.

## Decision

### One card per package, in the listing's list rendering only

The explorer listing draws each package as a card: its path, the opening of its
doc comment, a line of details, and the four links it
already had (Open, Browse, Source, Action; a pure package keeps Browse and
Source). The map rendering, the package's own directory and the rail are
unchanged. The cards replace the explorer branch of `ui/dir_list`, which now
lists a package's files only, and `DirLinkType`, whose explorer case had no
other user, goes with it.

### Every field comes from the chain, or from the indexer when one is set

| Field | Source | Without an indexer |
|---|---|---|
| Description | `vm/qdoc` package doc, first sentences up to 240 runes, package clause dropped | shown |
| Actions | `vm/qdoc` exported crossing functions | shown |
| Block, or Genesis | `vm/qpkgmeta_json` height | shown, absent on a node without that query |
| Date | indexer `Block(height)` | absent |
| Weekly users, Used … ago | `chainmap` activity aggregate | absent |

Cards carry no tags for now. A tag inferred from free text or imports
mislabels as often as it helps (an import of `r/gov/dao` does not make a realm
a DAO), and tags read from the code (`read-only`, `token`) were left out of
this first version to keep the card plain. Author-chosen categories wait for
Explore (#6273), whose `Category` and `Tagline` are the place for them.

Weekly users are the distinct addresses that called the realm over the last
seven days, as on the home page's "Top realms". "Used … ago" estimates the time
of the latest call from the window's average block rate, anchored on the tip
block's time rather than the reader's clock, so a cached aggregate never dates
an old call as recent. It costs no query beyond the tip block the window
already reads, and is off in between by as much as the block rate was uneven:
by days after a long halt.

The description keeps the author's words and case. Only the Go doc clause
naming the package itself ("Package foo is a", `foo` being the name in qdoc's
package line, matched with the backslash go/doc puts before an underscore in
markdown) is dropped, since the card's title says it. When a paragraph opens
with that clause, the card reads from it, so what comes before it, such as
the `v0 - Unaudited` disclaimer of most `p/nt` packages, is left out. It
stops before the next paragraph that opens with the package's name again:
go/doc joins the package comments of every file, so `fqname` and `mdalert`
stated their opening sentence twice and `urequire` ended on another file's
`XXX` line. Reading only the clause's paragraph was tried: on the 148
packages of `examples/` it fixed those three but cut a second sentence from
ten others (`mux`, `svg`, `coins`, ...); this rule changes only those three.
A doc comment with no such paragraph is read from its start.

### The cards live in `feature/chainmap`

`chainmap` already owns the other rendering of the same listing and the
activity aggregate. Putting the cards there reuses its `flight` cache and its
indexer wiring, and lets the map and the list share one activity scan. The
feature gains one optional dependency, `PackageReader`, implemented by the same
adapter that reads imports (`chainReader`, formerly `importReader`).

### A listing never waits more than 1.5 s for its cards

Each card's summary is read through a `flight` keyed by path: concurrent
readers share one fetch, the doc comment is reduced to its description once,
in the fetch, and a failure is remembered a minute. An answer is fresh for a
minute, then served while it is read again: a package can change under the
same path (a private realm redeployed, any realm reloaded by gnodev), and a
listing still renders at once. A node without `vm/qpkgmeta_json`, which the
client tells apart as `ErrClientUnknownQuery`, still gives a card without its
block line; any other metadata failure, such as a timeout, fails the read, so
the card keeps its last good answer.

A listing waits at most `cardsWait` (1.5 s). A card not ready by then shows
its path and links, and its fetch finishes for the next reader. A card whose
answer is only stale is still served once the wait has run out, without
starting a read. Because a
fetch outlives its request, a process-wide cap (`maxCardFetches`, 8) bounds
them across every reader, chain reads and indexer block lookups together: a
quarter of the RPC client's default and half of the indexer client's, so a
flood of cold listings never takes the slots the map, search and pages need.
It refuses at once rather than queue, as `importers` does for its lookups: a
card refused a slot stays blank and is not remembered.
`TestCards_FloodStaysUnderTheCap` runs 40 cold listings of 50 packages at
once and checks that no more than 8 reads ever run and every listing returns
within its budget.

What a request can make gnoweb do is bounded by data it does not choose: the
cards' cache keys are package paths from the node's listing (at most 1,000)
and deploy heights, never a value from the URL, and each cache holds at most
4,096 entries. When the summaries' cache is full, genesis packages go last:
the chain bounds those, while anyone can deploy enough packages to push the
others out. A node without `vm/qpkgmeta_json` cannot tell a genesis package
apart, so there eviction is oldest-first. Keeping only genesis packages across
requests was considered, but a listing of other packages would then read
every one on every load, and past what eight slots read in 1.5 s it would
never fill. The activity scan is one shared aggregate.

A fetch runs on singleflight's goroutine, where a panic is re-raised out of
reach of net/http's recover and would stop gnoweb. A doc comment is untrusted
input to the markdown parser, so every flight in the package recovers a
panicking fetch and remembers it as a failure, for at least a minute, even
in the imports flight, which remembers no other failure. errgroup does not recover either, and keeps only the
first error, so the goroutines a fetch fans out to (the activity scan's
bands, the importers scan's) run in a group that turns a panic into an error
and reports it over a sibling's failure. The flight logs a panic once, with
the stack it was raised on, and its readers do not log it again: a warm stale
flight serves its last good answer over the failure, so no reader would see
it, and a cold one hands the remembered failure to every reader for a minute.

The week's activity is never waited on. The scan starts beside the packages,
and once they are in, the cards show the aggregate the flight already holds,
fresh or stale; the scan carries on for the next reader, and a card whose
chain read missed the wait still shows it. An aggregate whose last refresh
failed is left off the cards: the indexer has stopped answering, and "over
the last 7 days" no longer ends now. The scan logs its failure once, where it
ends, since a warm flight serves the held aggregate over it and no reader
would see it. The tip's age was considered
instead, but nothing refreshes the aggregate between readers, and on a chain
without empty blocks the tip is the last transaction: either leaves an old tip
behind a scan that just succeeded. A listing of pure packages, which are
never called, does not ask for it. A cold listing of 142 packages filled 15,
29, 43 then 61 descriptions over four loads against gnoland-1; a warm one
renders as fast as before, whatever the indexer does.

### Plain text only

The description is the plain text of the doc comment's leading paragraphs,
from the one naming the package when there is one,
read the way `markdown.Lead` reads a page: image alt text is skipped, format
characters (bidi overrides, zero-width joiners) are dropped, raw HTML is not
kept, and the template escapes what remains. The doc comment is untrusted, so
`markdown.Summary` parses only its first 8 KiB, under the realm renderer's
emphasis guard.

### Built from what gnoweb already has

The buttons are `.b-btn` with a modifier for the touch size; the title is an
`h2` so screen readers can jump card to card, as the user page's cards do; the
actions are a labelled group, not a landmark per card. Package files keep
their plain rows. The `.b-list` row layout (name on the left, details on the
right) stays: the explorer listing no longer uses it, but the search results
page (#6411) does.

## Alternatives considered

- **README as a fallback description.** One more file read per package for the
  packages without a doc comment. Left out to keep a card to two RPCs.
- **Tags read from the code** (`read-only` for a realm with nothing to call,
  `token` for one exposing `Approve`, `Transfer` and `TransferFrom`). Cheap,
  since `vm/qdoc` already answers, but dropped for now; `r/nt/grc20reg` would
  be the authoritative source for `token`, yet exposes no cheap query by path.
- **A client-side fetch per visible card.** Avoids the wait entirely, but adds a
  JSON endpoint and a controller for what the server can render.
- **Deploy dates from the node.** The node has block times, but `ClientAdapter`
  has no block query; the indexer already answers `Block(height)` and caches it.
- **A visible `indexer` tag on activity.** Dropped from the design review: the
  line only exists when an indexer is set, and its tooltip names the source.

## Consequences

### Positive

- A reader sees what a package is before opening it, in both themes and on a
  phone, with the same four actions as before.
- Without an indexer, a card is complete for what the chain says; with one, it
  adds activity without another scan.

### Negative

- A cold listing waits up to 1.5 s, and a large one fills over several loads.
- Activity shows from the load after the first scan lands, and goes away while
  the indexer is down.
- A doc comment can say anything: the card shows a claim, under the package's
  real path, not a verified fact. GovDAO-curated text comes with Explore.
- Five icons move from the vendored markdown set into the chrome sprite, so
  the cards and realms share one definition each (`icons_gen.go` is unchanged).

### Files

- `feature/chainmap/cards.go`: `Cards`, `PackageReader`, caches and the
  description rule; `activity.go` tracks each realm's latest call.
- `components/view_directory.go`, `components/ui/pkg_cards.html`: the card
  data and markup; `views/directory.html` uses them.
- `markdown/summary.go`: `Summary`, the plain-text opening of a document.
- `handler_map.go`: `chainReader` and the wiring.
- `frontend/css/06-blocks.css`: `.b-pkg-cards`, `.b-pkg-card`.
- `components/ui/icons.html`, `markdown/icons/`: the moved icons.

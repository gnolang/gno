# Give the overview's render deadline to its page renderer

## Status

Implemented.

## The problem

[pr6577](pr6577_gnoweb_highlight_budget.md) bounds the time an overview page spends rendering its symbols' signatures and doc comments to one second. The bound lived in `components.BuildOverview`, in a `budgetedRenderer` that read the clock itself, and that had two effects.

- Past the deadline, the remaining symbols were written as bare escaped text. A page past its byte budget shows the same content as a plain-text block under a notice, so a page past its deadline came out unstyled with no explanation.
- Nothing outside `BuildOverview` could move the deadline, so a test that renders a lot on `$source` raced the clock. `TestHTTPHandler_DocPagesShareOneRenderBudget` checks the byte budget with three doc comments that each render 3 MB of HTML. On a CI runner the first two take more than a second. The time limit then ends the page before the byte budget does, and the test failed on master from pr6577 on. The bound's own tests slept for real.

## The decision

- `pageDocRenderer` takes the deadline, beside the byte budget it already holds. A zero deadline sets no time limit, which `$help`, the source view and standalone renders keep. The overview handler sets it to one second, starting after the README, as before.
- Each doc comment and signature is checked against the deadline before it renders. On a page with a deadline, chroma stops at that deadline instead of its own one-second limit, so a signature still being lexed when it passes stops at the next token.
- Past the deadline the page is spent, as when its byte budget runs out. That doc comment or signature and every later one are written as `<pre class="gno-render-plaintext">`, charged to the page, under one notice, "Content too slow to render". The page logs `render deadline passed` once.
- `formatSource` takes one deadline, and when it stops it writes nothing and reports it. A page with a deadline counts the stop as its deadline passing. A page without one, such as the source view, serves that file alone as plain text under "Content too slow to highlight", as before.
- `BuildOverview` reads no clock, and hands its symbols the renderer it is given.
- `HTTPHandler` keeps the budget in an unexported field, which the tests set through `export_test.go`. Left zero, as in a handler built as a struct literal, it takes the default second.
- A `Renderer` that is not an `*HTMLRenderer` gets no byte budget, as before, but gets the deadline: past it, each of its calls is refused and the overview writes that source escaped, as `budgetedRenderer` did.

## What stays the same

- The signatures and doc comments of one page share one second, checked before each call. Past it, each costs one escape of its source.
- The README is not charged to the deadline.
- The package doc renders first: `BuildOverview` renders it at once, while the symbols render as the template writes them.

## Alternatives considered

**The deadline as an `OverviewInput` field.** It lets the tests set the deadline, but leaves the two fallbacks different.

**Asserting the page size on `$source` instead of the plain-text blocks.** It does not depend on the clock, but on a slow runner the time limit would hide a regression of the byte budget.

**An injected clock.** The deadline also reaches chroma's per-token check, which reads the real clock, so a fake clock would have to be threaded through the renderer.

## Consequences

- An overview past its deadline shows the remaining symbols as plain-text blocks under one notice, as a page past its byte budget does, and logs it.
- When the page's deadline cuts a signature in chroma, the page shows its own notice once, rather than the source view's notice over that signature and bare text after it.
- gnoweb's tests of the overview's time limit set the deadline instead of waiting for it. The chroma test gives a signature a deadline already past and expects chroma to stop at its first token.
- A page whose deadline is more than one second away gives a signature that long, not one second. The overview's deadline is one second away when its symbols start, so only the tests' longer deadline reaches this case.
- The package doc goes through the page's deadline. On a server so loaded that the second passes before it renders, it shows as plain text too, where `budgetedRenderer` never refused it.
- The app hash and gas costs do not change. gnoweb is its own binary and holds no chain state.

# Stop a link's `]` from walking the paragraph before its `[` in gnoweb

## Status

Implemented.

## The problem

When a `]` closes a link, goldmark v1.8.2's `processLinkLabel`
(`parser/link.go:244-253`) calls `ProcessDelimiters(bottom)`. That walks the
inline nodes back from the last delimiter to `bottom` to find the first closer
(`parser/delimiter.go:163-170`), matches the delimiters in between, and calls
`ClearDelimiters(bottom)`, which walks the same nodes again
(`parser/parser.go:362-374`). `bottom` is the last delimiter when the label's
`[` opened (`pushLinkBottom`, `link.go:409-421`). When there was none, it is a
nil delimiter that no node equals, so the walk runs to the start of the
paragraph. The walk runs whenever a delimiter was pushed since the `[`, so a
label holding a pending `*`, `_` or `~` walks the whole paragraph before it,
however few labels are open.

`ExtEmphasis` lets 1000 delimiters into a block, so about 1000 links can each
walk the paragraph. `a`, then `x\n` up to 1 MiB, then `[a*](/u)` 999 times
costs 29.8 s wall, 28.9 s CPU, through `RenderRealm`. The documentation and
`<gno-foreign>` renderers cost the same at 32 and 128 KiB, except that the
documentation one has no strikethrough, so `~` is text there. A delimiter
before the labels does not help: the walk stops at it, at the top of the
paragraph. For a fixed number of links the cost grows linearly with the
paragraph, so tests that time n against 4n do not see it; the problem is the
factor of 1000. This code is unchanged through goldmark v1.8.7.

## The decision

`lineIndexedParser`, the wrapper `ExtLabelValue` installs around goldmark's
link parser, pushes a fence onto goldmark's delimiter stack just before each
`[` or `![` reaches goldmark. A fence is a zero-length delimiter that neither
opens nor closes. goldmark records it as the label's bottom, so both walks
stop at the label. The wrapper hands the fence back to goldmark to append
right after the label, where a link takes it in with its text. The `]` that
closes the label removes it, and `CloseBlock` removes the ones still open when
a 33rd label closes the others. The fences sit in a stack in the parse
context, one per open label, and that stack's length is now the open-label
count the 32-label cap reads.

Pages render as before. Goldmark's own bottom was the last delimiter when the
`[` opened, so every delimiter pushed since lies after the fence and none
between the two. `ProcessDelimiters` looks for openers only after the bottom,
so it finds the same closers and openers. At the end of a block a fence still
open is skipped, like any delimiter that can neither open nor close, and
removed with the rest. The fence goes after the label, not before, so a label
that turns back into text still merges with the text before it, as in
goldmark.

The same 1 MiB page renders in 0.23 s, as fast as with `[ab](/u)` labels.
73,438 documents render with the same HTML, page metadata and AST as the code
before this fix, through `RenderRealm`, `RenderDocumentation` and a bare goldmark
instance. They are the 652 CommonMark spec examples, goldmark's 70 `extra.txt`
examples, the 104 Markdown files under `docs/` and `examples/`, 612 written
variants and 72,000 random documents dense in brackets and delimiters.

## Alternatives considered

- **Cap the links per block that close around a pending delimiter.** That
  only scales the cost down: 32 such links still walk a 1 MiB paragraph 32
  times. A paragraph listing many `[**name**](/u)` links would also lose the
  links past the cap.
- **A lower emphasis cap.** The cost scales with it linearly, so any cap large
  enough for real pages still allows seconds.
- **The label's own node as the bottom.** The opener search stops only at a
  delimiter, so it would run past the `[` and pair a `*` before the label with
  one inside it. The bottom has to be a delimiter on goldmark's stack.
- **The fence before the label.** Less code, since goldmark appends the
  label itself, but a label that turns back into text then stays a separate
  text node from the text before it: the same HTML, a different AST.
- **A fork of goldmark's link parser or `ProcessDelimiters`.** Both are
  goldmark-private, and a fork is more code to keep in step.

## Consequences

- Pages, and their AST, render as before: a fence never outlives its label.
  `TestExtLabelValueRendersAsGoldmark` compares both with goldmark alone,
  down to each text node's span, so a fence moved before its label fails it.
- Each `]` walks only its own label's nodes. In
  `TestExtLabelValueLinkWalkStopsAtLabel`, 999 links walk 999 nodes after a
  paragraph of 1000 lines or 4000; the code before this fix walks 1,499,499
  and 4,496,499.
- The fix relies on goldmark taking `pc.LastDelimiter()` as a label's bottom
  at `[` and leaving that bottom on the stack at `]`. A goldmark update that
  changes either should fail `TestExtLabelValueLinkWalkStopsAtLabel`,
  `TestExtLabelValueDropsFences` or the render tests.
- Each label allocates a fence. Rendering 1 MiB of `[` through
  `RenderRealm` allocates 1,110 MB against 886 MB and takes 0.77-0.85 s
  against 0.61-0.68 s; 1 MiB of `[a](/u)` allocates 202 MB against 170 MB.
  Reusing the fences the stack drops would remove that, at the price of an
  invariant on which slots hold detached nodes.
- Removable once goldmark stops the walk at the label.
- Not fixed: `Summary` (`summary.go`) parses the first 8 KiB of a package's
  doc comment with `ExtEmphasis` but without `ExtLabelValue`. There the
  worst shape measured costs about 16 ms, against 0.5 ms without the
  delimiter, once per package card, which is cached.

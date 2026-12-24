# Cap how many link labels a block holds open in gnoweb

## Status

Implemented.

## The problem

goldmark v1.8.2 handles each `]` that closes a link label by walking every
inline node after the label's `[` (`containsLink`), and, for a shortcut
reference, copying that text through the reader's `Value`. Its 998-byte check
limits the span of the brackets still open, not the label being closed, so up
to 999 nested labels can each walk and copy the same body, whatever its size.

999 `[`, a 1 MiB body of one node per byte, and 999 `]` cost 11 to 15 s of
CPU per render through `RenderRealm`, and the parse takes no context. The
realm, documentation and `<gno-foreign>` renderers are all affected. The code
is unchanged through goldmark v1.8.7.

## The decision

`lineIndexedParser`, the wrapper `ExtLabelValue` already installs around
goldmark's link parser, counts the labels goldmark holds open in the block.
When a 33rd opener (`[` or `![`) arrives, it first calls goldmark's own
`CloseBlock`, which turns the 32 open labels into text exactly as the end of
their block would, then lets goldmark open the new one. The count is the
length of the wrapper's stack of label fences
(`pr6638_gnoweb_link_delimiter_walk.md`), which `CloseBlock` empties at each
block's end. `containsLink` then walks, and `Value` copies, each node at most
32 times.

The same input renders in about 0.6 s; 32 nested labels, the worst case left,
in about 0.9 s at 1 MiB. All 652 CommonMark spec examples and 20,000 random
bracket-heavy documents render as before. Only blocks that hold 33 labels open
at once change.

## Alternatives considered

- **Treat the 33rd opener as text.** Smaller, but each later `]` then closes
  an older opener: `[0, 1) ` 40 times followed by `[a](/u)` becomes one link
  whose text runs across the whole line. Closing the open labels keeps that
  link as goldmark renders it.
- **Remember per label whether it holds a link,** so `containsLink` never
  re-walks. `containsLink` and the label state are goldmark-private and run
  before anything the wrapper sees, so this needs a fork of the link parser,
  and it would still leave the 999 copies.
- **A smaller render cap.** The cost is about 999 times the body, so any cap
  large enough for real pages still allows seconds of CPU.

## Consequences

- When a block opens a 33rd link label while 32 are open, those 32 render
  as text. CommonMark sets no such limit; it sits next to the
  32-level parenthesis cap on link destinations, which cmark also uses.
- goldmark stops resolving labels once the brackets still open span more than
  998 bytes. Closing them every 32 keeps that span short, so a link written
  after many unclosed brackets now renders, as CommonMark says it should.
- Text after the 32 closed labels is no longer inside a link label, so
  `@user` and `g1…` mentions there render as profile links, as they would
  after the block's end. The author could write the same mention anywhere
  else on the page.
- Removable once goldmark bounds the work per `]`: the guard is the
  `maxOpenLinkLabels` check at the top of `lineIndexedParser.Parse`.
- A `]` that closes a link or image, inline or by reference, around a
  pending `*`, `_` or `~` delimiter made goldmark walk back to the last
  delimiter before the label's `[`, or to the start of the paragraph,
  however few labels are open. The label cap does not touch that walk;
  `pr6638_gnoweb_link_delimiter_walk.md` stops it at the label.
- Not fixed: `Summary`, which reads a package's doc for its card, parses
  with its own goldmark instance, which has no `ExtLabelValue`. It reads at
  most 8 KiB, where 998 nested labels cost about 30 ms instead of about
  1.5 ms with the cap. Adding `ExtLabelValue` there is left to a follow-up,
  since another change rebuilds that instance.

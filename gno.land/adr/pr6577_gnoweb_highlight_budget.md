# Bound gnoweb's syntax-highlighting cost

## Status

Implemented.

## The problem

gnoweb highlights code it does not control with chroma, on pages that need no
authentication: a package's files in the source view, the fenced code blocks
of a realm's `Render` output, doc comments on the `$help` and overview pages,
and every symbol signature on the overview page.

Many chroma lexers are regexp2 patterns that rescan the rest of the input at
every position, so their time grows with the square of the input. Measured on
chroma v2.26.1 through gnoweb:

- `go`: a raw string of repeated `{{/*a}}` is handed to a template sub-lexer,
  tens of seconds at 64 KiB; a fence of unclosed `/*a` grows the same way,
  7.3 s at 21 KB.
- `bash` on distinct heredoc words, `apacheconf` on `<`, `agda` on newlines:
  18 s for 20 KB of `<`.
- `toml` on a quote followed by a run of backslashes: each such segment
  backtracks until the 250 ms match timeout chroma sets on its regexp2 patterns, about 0.4 s per 42 bytes.
- `markdown`, the source view's lexer for `.md` files: 9.0 s for 32 KiB of
  newlines, and it highlights each fence with the lexer its tag names.
- gnoweb's own `gno.mod` lexer: its module-path rule never matched and was
  retried to the end of the run at every slash, 4.4 s at 16 KB.

Chroma's cost is also linear in the size of what it lexes, with nothing
bounding it in the source view: 1 MiB of markdown headings allocates 445 MB.
goldmark-highlighting also built a chroma formatter for every fence: 80,000
empty fences took 5.8 s.

A size cap alone does not bound any of this, since every figure above sits
under 1 MiB. Nor does a per-call bound alone: the overview page makes one
render call per symbol, and go/doc copies a promoted method's doc onto every
type that embeds it, so a small package multiplies one slow render.

## The decision

Each path gets the bound its renderer allows.

- **Code blocks.** gnoweb renders realm fences with its own goldmark renderer,
  `markdown.ExtHighlight`, instead of goldmark-highlighting's, which runs the
  lexer with no way to stop it. chroma's HTML formatter only drains the token
  iterator it is given, so the renderer hands it one that checks the clock
  before each token: past the deadline it returns the rest of the block as one
  plain-text token, then ends. Doc code blocks, `ExtCodeExpand`, go through
  the same code, so a doc comment's fence is highlighted only when its tag is
  on the allowlist.
- **One budget per page.** A `HighlightBudget` of 100 ms is shared by every
  block of a page, and each block is charged its whole time, chroma's setup
  and formatting included. Once it is spent, the remaining blocks render
  unhighlighted without touching chroma, in the markup goldmark-highlighting
  emits for a tag it has no lexer for, `<pre><code class="language-…">`, or
  `<pre><code>` inside the doc disclosure. A page is one `RenderRealm` call;
  the doc comments of a page rendered through `pageDocRenderer` (`$help` and
  the overview) share one budget, and any other `RenderDocumentation` call
  has its own. The budget travels in the parser
  context and an AST transformer pins it on the document, since renders run
  concurrently on one shared renderer.
- **Bounded overrun.** chroma sets a 250 ms timeout on every rule's regexp,
  and regexp2 reads it off a clock that ticks every 100 ms. A timed-out rule
  counts as no match, and chroma tries the next rule, so a page overruns its
  budget by the token being lexed when the deadline passes, which pays every
  rule that times out at its position. Only tags whose lexer was measured to
  take at most one timed-out match per token are highlighted: `go` and its
  alias `golang`, `bash`, `sh`, `shell`, `json`, `toml`, `text`, `txt` and
  `plaintext`. The worst
  token measured among them took 0.4 s, over the inputs above, every
  one-character repeat at 16 KiB, every two-character repeat of 37 characters
  at 4 KiB, and the slowest of those again at 1 MiB. `yaml` is left out: two
  of its rules time out on one token, 0.9 s for the page. For the same reason
  `go` fences use chroma's go lexer with each raw string lexed as one string
  token: chroma hands a raw string's body to its Go template lexer, where two
  rules time out on one token, 0.8 s for the page. Every other tag renders
  unhighlighted.
- **Block size.** The deadline stops lexing only: chroma still formats the
  rest of a cut block, one span per line. A block over 64 KiB therefore
  renders unhighlighted, which keeps a 1 MiB fence at the cost it had before
  this change, about 0.1 s, rather than 0.3 to 0.6 s.
- **Concurrency.** At most `GOMAXPROCS` blocks are highlighted at once across
  all requests. A block that finds no free slot renders unhighlighted rather
  than wait.
- **Source view.** `RenderSource` serves input over 1 MiB as escaped plain
  text, the fallback `RenderRealm` and `RenderDocumentation` already used. It
  pulls tokens one at a time from chroma's lazy iterator and falls back to
  plain text, under a notice naming the time limit, once one second has
  passed. `.md` and `.mod` files take the plain-text lexer.
- **Overview page.** The signatures and doc strings of one page share one
  second, checked before each call. Once it has passed, the remaining
  symbols render as escaped plain text. The deadline also reaches the
  source view's clock, so a signature still being lexed when it passes
  stops at its next token rather than lexing for its own second. Symbols
  thus cost one second plus that token, which the source view's go lexer
  can make two timed-out matches: 1.5 s in the worst case measured, against
  2.3 s when each call took its own second.
- **`gno.mod`.** The custom lexer is deleted. `gnomod.toml` replaced the
  format, and the rule that gave the lexer its purpose never matched.

The largest `.gno` file under `examples/`, 78 KB, highlights in 27 ms, so the
source view's budget leaves normal files highlighted.

## Alternatives considered

**A byte budget per page with only the plaintext lexer.** It bounds the cost
before rendering, but removes syntax colour from every fence and doc example.

**A deadline per fence.** A page of many fences would pay it once per fence.

**Patching the slow lexer rules.** Each lexer above fails on a different
shape, and a fence can name any of chroma's lexers.

**Dropping `gno.mod` from the files a package may carry.** It changes which
packages the chain accepts, a hardfork, and leaves the fence path open.

## Consequences

- A page spends at most 100 ms highlighting, plus one regexp match and the
  formatting of the block it cut: 0.5 s to 0.65 s in the worst cases measured, the higher figure on a loaded machine; the overview page
  spends one such budget on its README and one on its doc comments. Past it,
  blocks are uncoloured, so how much of a page is coloured can depend on
  server load.
- Fences tagged outside the allowlist, `yaml` or `javascript` for instance,
  and blocks over 64 KiB are no longer coloured. `gno` fences stay
  uncoloured, as chroma has no `gno` lexer.
- Go template syntax inside a raw string in a `go` fence now renders as part
  of the string.
- Attributes after a fence's tag, such as `{hl_lines=[2]}`, are ignored: no
  fence under `examples/` or `docs/` carries one.
- Doc code blocks now coalesce adjacent tokens of one type into one span, as
  realm fences always did; the classes are unchanged.
- `.md` and `.mod` files in the source view are shown unhighlighted.
- A file that takes more than one second is shown as plain text.
- gnoweb no longer depends on goldmark-highlighting.
- The app hash and gas costs do not change. gnoweb is its own binary and holds
  no chain state.

# Count steps, not time, in gnoweb's flakiest linear-time tests

## Status

Implemented.

## The problem

gnoweb's linear-time tests render an input of n units and one of 4n, keep the fastest of a few runs of each, and fail when the larger takes 10 times as long or more: 4 times is linear, 16 quadratic. On `ci / gnoland` they fail on code that is linear. Between 2026-11-16 and 2026-12-09, `TestFrameGridScanLinear` failed in 13 runs and `TestLinkRefDefsLinear` in 11, on master and on branches that do not touch gnoweb. `TestFormSelectsLinear` failed in 2, and `TestIconParseLinear`, `TestMathOneExpressionPerLineIsLinear` and `TestRenderer_LinkParseIsNotQuadratic` in 1 each.

`ci / gnoland` runs every package of `gno.land` at once on a 4-vCPU runner, so a test process often waits for a CPU. The fastest of five short runs can fall between those waits; the fastest of five runs four times as long cannot. The wall clock counts the waits, so the larger input comes out slower than its work. In a container limited to 4 CPUs, running `./gno.land/...` as CI does, 20,000 and 80,000 link reference definitions gave ratios from 4.15 to 12.02.

## The decision

Three tests count the steps of the loop they guard instead of timing it, and a fourth sets a deadline already past:

- `TestFrameGridScanLinear` parses the page's text lines as blocks that count the steps taken to and from them among their siblings, so a walk counts whether the frame parser or a transformer takes it. 4n pages must take fewer than 8 times the steps of n pages. They take 4 times; a scan restarted per block takes 16.
- `TestLinkRefDefsLinear` bounds the lines each call of goldmark's link reference definition transform reads, since a call costs its definitions times its lines. The definitions sit in a quote whose node records the lines of each window `linkRefDefWindows` inserts there to hand the transform: at most `2*linkRefDefWindow`. A wrapper that replaces the transform in goldmark's default list, so it keeps goldmark's priority, which `linkRefDefWindows` and `linkRefDefRestore` run around, records what goldmark's own call reads after the windows: at most one line.
- `TestMathOneExpressionPerLineIsLinear` hands the inline math parser a reader that counts the lines `block.Value` steps back over, as goldmark's block reader does from the paragraph's last line. The count must not pass the paragraph's line count. Reading the expressions from the lines takes none. The 1 MiB render keeps the old test's 10 s bound, about 40 times what it takes: no count reaches a quadratic that reads the lines some other way.
- `TestPageDocRenderer_ChromaStopsAtThePageDeadline` gives a page a deadline already past and expects `pageDocRenderer.highlight` to stop at chroma's first token. `highlight` is the deadline choice `RenderSource` made in a closure, now a method `RenderSource` calls.

Each counting test builds or wraps the goldmark piece it counts, as `TestIconAncestorStepsLinear` does, so gnoweb's code holds no counter for tests.

Each counted render runs under `finishWithin`, which fails the test, naming the input and printing every goroutine's stack, when the render has not returned after a minute. A regression that loops forever then fails one test, rather than hanging the package until the 30-minute `-timeout` that `make test` and `ci / gnoland` pass to `go test`. Several of these loops move forward only on some branches: the frame loop advances only by moving a block under the frame, and the windows' loop only by starting the next window later. `convertWithin`, the fuzzer's guard, uses `finishWithin` too.

Each test fails with the guard it protects reverted:

| test | guard reverted | count, current code | count, guard reverted |
|---|---|---|---|
| frame, half inside | scan not stopped at the frame's close | 45,000 to 180,000 steps, 4.0 times | 2,565,000 to 40,260,000, 15.7 times |
| frame, unclosed | scan restarted per block | 45,001 to 180,001 steps, 4.0 times | 13,042,501 to 208,170,001, 16.0 times |
| frame, half inside | scan started at the parent's first child | 45,000 to 180,000 steps, 4.0 times | 540,000 to 8,160,000, 15.1 times |
| frame, half inside | the document's children walked at each frame tag, while parsing | 45,000 to 180,000 steps, 4.0 times | 2,040,000 to 32,160,000, 15.8 times |
| frame | block never moved under the frame | finishes | still running after 1m0s |
| link reference definitions | windows off | windows of 256 lines, then at most 1 line | no window |
| link reference definitions | the rest handed back whole | windows of 256 lines, then at most 1 line | 20,002 to 39,873 lines in goldmark's own call |
| link reference definitions | the whole paragraph in one window | windows of 256 lines | windows of 20,000 to 40,002 lines |
| link reference definitions, long title | a window doubles until it holds two definitions | windows of 512 lines at most | windows of 16,384 lines |
| math | expression read back through `block.Value` | 0 steps | 8,386,560 steps over 4,096 lines |
| math | the paragraph's lines walked up to each expression | 1 MiB renders | still running after 10s |
| chroma | `highlight` ignores the page's deadline | `errSlowHighlight` | nil |

`TestIconParseLinear`'s table-cells case rendered no table at 4n: 10,000 rows of 2 cells pass `MaxTableCellsPerConvert`, so the input stayed a paragraph. Its n is now 2,047, the most that keeps 4n rows a table. The 4n input now renders a table and takes about `assertLinear`'s 20 ms floor, below which no ratio is compared, so a busy machine fails this case more often than master's version did. With 32 busy loops on 16 CPUs it failed 25 of 80 runs, where master's version failed 12 of 80; idle, neither failed in 40.

## What stays timed

The other linear-time tests keep the wall clock, and their flakiness. In none of them can a test count the work without a counter in gnoweb's code:

- `TestFormSelectsLinear` guards a scan of the form's elements, a slice read by type assertion.
- `TestRenderer_LinkParseIsNotQuadratic` guards gnoweb's renderers wiring `ExtLabelValue`, the search in `lineIndexedReader.Value` over a `text.Segments`, a concrete type, and the rejected destinations its `PeekLine` hides. A reader under `lineIndexedParser` could count the walk back through `block.Value` with the extension off, but none of those three.
- `TestIconParseLinear` guards `scanGnoTag`, which reads a `[]byte`.
- `TestFootnotesLinearProductionRender`, `TestRenderer_LinkRefDefsLinear`, `TestHTMLRenderer_RenderDocumentation_HeadingAttributesLinear`, `TestDocHeadingIDsLinear`, `TestDetailsQuoteMarkersLinear`, `TestDetailsQuoteMarkersTrailingSpaceLinear`, `TestMathDisplayOpenerInDeepContainersIsLinear` and the other callers of `assertLinear` have not failed on CI.

## Alternatives considered

**CPU time.** `getrusage(RUSAGE_SELF)` leaves out the waits for a CPU, and took the link reference ratios to 3.75 to 5.57 under the same load. One run of the gno.land suite still failed `TestLinkRefDefsLinear/mid-line`. CPU time also counts the collector's marking on other threads.

**Allocation counts**, which took `TestIconHeadingIDsLinear` off the busy runners in #6432. Of about 30 reverted guards across these tests, the bytes allocated separated two: `x/net/html` back in the icon parser, and goldmark's own heading attributes, which copy each class value. The other quadratic loops scan bytes, compare, move memory or walk the tree, and allocate nothing per step. `TestIconHeadingIDsLinear` separates because goldmark's ID generator allocates for every suffix it tries.

**Counters in gnoweb's code** would count every test's loop, forms and icons included. Each would add a hook to production code that only tests read.

**Fewer packages at once on CI.** The wall clock would hold, but `ci / gnoland` would slow for every package.

## Consequences

- The counts read no clock, and the chroma test sets a deadline already past. A busy runner cannot fail them. The clocks left are `finishWithin`'s minute and the 1 MiB math render's 10 s, which never failed on CI.
- A count covers the regressions it sees, not every quadratic in the path. The math count sees reads through `block.Value`, and its 10 s bound catches another quadratic only near the original bug's size. The frame count sees steps between blocks, so a look-ahead that scans the source text instead goes uncounted. The link reference count sees the lines of each window, so a walk to a window's definitions that starts at the parent's first child goes uncounted; the timed `TestRenderer_LinkRefDefsLinear` fails it, at ratios of 15 to 18 against a bound of 10.
- The link reference test counts windows inside a quote. `linkRefDefWindows` runs the same code under any parent, and `TestLinkRefDefsMatchGoldmark` covers top-level paragraphs.
- The math reader counts the steps goldmark v1.8.2's block reader takes back in `Value`. If goldmark searched there instead, the count would still fail a parser that reads expressions back through `Value`.
- With a guard reverted, the counted tests fail in seconds. Against a scan restarted per block, the frame test fails in under a second, where the timed one took 160 s.
- The app hash and gas costs do not change. gnoweb is its own binary and holds no chain state.

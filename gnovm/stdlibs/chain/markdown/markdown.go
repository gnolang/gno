// Package markdown is the Go-side implementation of the chain/markdown
// gno stdlib. See markdown.gno for the public contract.
package markdown

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// maxForeignBlocksPerConvert caps the number of <gno-foreign> blocks a
// single markdown render admits (the gnoweb renderer drops openers
// beyond it). Single source of truth: the gnoweb foreign renderer reads
// it via MaxForeignBlocksPerConvert, and realms read the same value
// from gno via the native of the same name.
const maxForeignBlocksPerConvert = 256

// MaxForeignBlocksPerConvert returns maxForeignBlocksPerConvert. It
// backs the gno native of the same name (callable from realms) and is
// also the Go accessor the gnoweb foreign renderer uses.
func MaxForeignBlocksPerConvert() int { return maxForeignBlocksPerConvert }

// ---------- StripBidiAndZeroWidth ----------

func StripBidiAndZeroWidth(s string) string {
	// Fast path: all stripped codepoints lie in U+200B..U+FEFF, all of
	// which require a 3-byte UTF-8 sequence whose lead byte is 0xE2 or
	// 0xEF. Check the bytes directly (strings.ContainsAny is rune-based
	// and would mis-handle these continuation-expecting bytes).
	if !containsAnyByte(s, 0xe2, 0xef) {
		return s
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		r, sz := utf8.DecodeRuneInString(s[i:])
		if isBidiOrZeroWidth(r) {
			i += sz
			continue
		}
		out = append(out, s[i:i+sz]...)
		i += sz
	}
	return string(out)
}

func isBidiOrZeroWidth(r rune) bool {
	switch {
	case r >= 0x200B && r <= 0x200F: // ZWSP, ZWNJ, ZWJ, LRM, RLM
		return true
	case r >= 0x202A && r <= 0x202E: // LRE, RLE, PDF, LRO, RLO
		return true
	case r >= 0x2066 && r <= 0x2069: // LRI, RLI, FSI, PDI
		return true
	case r == 0xFEFF: // BOM / ZWNBSP
		return true
	}
	return false
}

// ---------- NormalizeBreaks ----------

func NormalizeBreaks(s string) string {
	if !strings.ContainsAny(s, "\r") {
		return s
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\r' {
			out = append(out, '\n')
			if i+1 < len(s) && s[i+1] == '\n' {
				i++ // skip the \n in \r\n
			}
			continue
		}
		out = append(out, s[i])
	}
	return string(out)
}

// ---------- EscapeInline / EscapeTitle ----------

var inlineEscapeSet [128]bool
var titleEscapeSet [128]bool

func init() {
	for _, c := range []byte{'\\', '*', '_', '[', ']', '(', ')', '~', '>', '-', '+', '.', '!', '`', '#', '<', '&'} {
		inlineEscapeSet[c] = true
	}
	titleEscapeSet = inlineEscapeSet
	titleEscapeSet['"'] = true
	titleEscapeSet['\''] = true
}

func EscapeInline(s string) string { return escapeWithSet(s, &inlineEscapeSet) }
func EscapeTitle(s string) string  { return escapeWithSet(s, &titleEscapeSet) }

func escapeWithSet(s string, set *[128]bool) string {
	// Pre-scan: skip allocation if no byte needs escaping and no NUL.
	work := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 0 || (c < 128 && set[c]) {
			work = true
			break
		}
	}
	if !work {
		return s
	}
	out := make([]byte, 0, len(s)+8)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 0 {
			out = append(out, "\xef\xbf\xbd"...) // U+FFFD
			continue
		}
		if c < 128 && set[c] {
			out = append(out, '\\')
		}
		out = append(out, c)
	}
	return string(out)
}

// ---------- PercentEncodeURL ----------

func PercentEncodeURL(s string) string {
	work := false
	for i := 0; i < len(s); i++ {
		if needsPercentEncode(s, i) {
			work = true
			break
		}
	}
	if !work {
		return s
	}
	out := make([]byte, 0, len(s)+16)
	for i := 0; i < len(s); i++ {
		if needsPercentEncode(s, i) {
			c := s[i]
			out = append(out, '%', hexDigit(c>>4), hexDigit(c&0xF))
			continue
		}
		out = append(out, s[i])
	}
	return string(out)
}

func needsPercentEncode(s string, i int) bool {
	c := s[i]
	if c <= 0x20 || c == 0x7F || c >= 0x80 {
		return true
	}
	switch c {
	case '"', '\'', '(', ')', '<', '>', '\\', '`', '{', '|', '}', '^':
		return true
	case '&':
		return startsEntityReference(s, i)
	case '%':
		// Bare % (not followed by two hex digits) gets encoded.
		if i+2 >= len(s) || !isHex(s[i+1]) || !isHex(s[i+2]) {
			return true
		}
	}
	return false
}

// skipEscapeBefore returns i advanced past a `\` that escapes want.
// UnescapePunctuations runs BEFORE the reference resolvers, so `&\#x6a;`
// and `&#x6a\;` both reach a resolver as `&#x6a;`; matching the reference
// shape literally would let the escape hide it from us and reveal it to
// the renderer. Only ASCII punctuation is escapable, which is why the
// byte is checked: in `&\name;` the `\n` survives unescaping, so no
// reference forms and the `&` stays bare.
func skipEscapeBefore(s string, i int, want byte) int {
	if i+1 < len(s) && s[i] == '\\' && s[i+1] == want {
		return i + 1
	}
	return i
}

// endsReference reports whether the `;` closing a reference sits at i,
// allowing for the `\;` form.
func endsReference(s string, i int) bool {
	i = skipEscapeBefore(s, i, ';')
	return i < len(s) && s[i] == ';'
}

func startsEntityReference(s string, i int) bool {
	i = skipEscapeBefore(s, i+1, '#')
	if i >= len(s) {
		return false
	}
	if s[i] == '#' {
		i++
		if i < len(s) && (s[i] == 'x' || s[i] == 'X') {
			i++
			start := i
			for i < len(s) && isHex(s[i]) {
				i++
			}
			return i > start && endsReference(s, i)
		}
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return i > start && endsReference(s, i)
	}
	if !isASCIIAlpha(s[i]) {
		return false
	}
	for i++; i < len(s) && isASCIIAlphaNumeric(s[i]); i++ {
	}
	return endsReference(s, i)
}

func percentEncodeEntityReferences(s string) string {
	first := -1
	for i := 0; i < len(s); i++ {
		if s[i] == '&' && startsEntityReference(s, i) {
			first = i
			break
		}
	}
	if first < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteString(s[:first])
	for i := first; i < len(s); i++ {
		if s[i] == '&' && startsEntityReference(s, i) {
			b.WriteString("%26")
		} else {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func isASCIIAlpha(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isASCIIAlphaNumeric(c byte) bool {
	return isASCIIAlpha(c) || c >= '0' && c <= '9'
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'A' && c <= 'F') || (c >= 'a' && c <= 'f')
}

func hexDigit(n byte) byte {
	if n < 10 {
		return '0' + n
	}
	return 'A' + (n - 10)
}

// ---------- MatchCharsetN ----------

func MatchCharsetN(s string, firstLo, firstHi, restLo, restHi uint64, minLen, maxLen int) bool {
	n := len(s)
	if n < minLen || n > maxLen {
		return false
	}
	if n == 0 {
		return minLen == 0
	}
	if !inBitmap(s[0], firstLo, firstHi) {
		return false
	}
	for i := 1; i < n; i++ {
		if !inBitmap(s[i], restLo, restHi) {
			return false
		}
	}
	return true
}

func inBitmap(c byte, lo, hi uint64) bool {
	if c >= 128 {
		return false
	}
	if c < 64 {
		return (lo>>uint(c))&1 != 0
	}
	return (hi>>uint(c-64))&1 != 0
}

// ---------- CodeFence ----------

// maxCodeFenceMinCount bounds the fence minCount alone can ask for: the fence
// is built in Go before gas or the VM allocation limit sees its length.
const maxCodeFenceMinCount = 1024

func CodeFence(content string, minCount int) string {
	minCount = min(max(minCount, 1), maxCodeFenceMinCount)
	longest, cur := 0, 0
	for i := 0; i < len(content); i++ {
		if content[i] == '`' {
			cur++
			if cur > longest {
				longest = cur
			}
		} else {
			cur = 0
		}
	}
	n := max(longest+1, minCount)
	out := make([]byte, n)
	for i := range out {
		out[i] = '`'
	}
	return string(out)
}

// ---------- EscapeBlockHazards ----------

// blockHazardsMode selects which doc-spoof and table-injection
// defenses run inside escapeBlockHazardsImpl. Realm-binding defenses
// that stay unconditional in BOTH strict and Rich modes (bracket
// walker, <gno-…> extension delimiter, CM §4.6 HTML block types 1-5
// openers, fenced-code-block state machine, U+2028/U+2029/U+0085
// fold) are not represented as flags — they always fire.
type blockHazardsMode int

const (
	modeEscapeLineLeader blockHazardsMode = 1 << iota
	modeEscapeSetext
	modeEscapePipe

	// modeStrict is the strict-mode policy: all doc-spoof defenses
	// on. ANY new bit added to blockHazardsMode MUST be OR'd in here
	// so EscapeBlockHazards's strict posture stays the union of all
	// defenses. Forgetting to extend this constant silently weakens
	// strict callers (sanitize.Block) — there is no compile-time or
	// test-level catch for the omission besides per-defense unit
	// tests.
	modeStrict = modeEscapeLineLeader | modeEscapeSetext | modeEscapePipe
)

// EscapeBlockHazards is the strict variant (used by sanitize.Block).
// All doc-spoof, setext, and GFM-table-row defenses are on.
func EscapeBlockHazards(s string) string {
	return escapeBlockHazardsImpl(s, modeStrict)
}

// EscapeBlockHazardsRich is the permissive variant (used by
// sanitize.BlockRich). Line-leader (#, >, list markers, thematic
// breaks), setext-underline, and GFM table-row `|` escapes are all
// skipped — the user can compose multi-section markdown structure
// including tables. Realm-binding defenses (bracket walker,
// <gno-…> extension delimiters, CM §4.6 HTML block types 1-5
// openers, fenced-code-block state machine, U+2028/U+2029/U+0085
// fold) stay on — these are mode-independent security defenses,
// not stylistic preferences. NUL→U+FFFD replacement and
// bidi/zero-width strip run at the Gno layer (sanitize.BlockRich)
// before reaching this native, not here.
//
// Cross-paragraph promotion (user `===`/`---` setext or
// `|---|---|` table-separator at start or end of input reaching
// into adjacent realm chrome) is neutralized at the Gno layer by
// sanitize.BlockRich emitting `\n\n` (CM blank line, i.e.
// paragraph break) on BOTH sides of the user content — symmetric
// isolation against backward and forward attacks.
func EscapeBlockHazardsRich(s string) string {
	return escapeBlockHazardsImpl(s, 0)
}

func escapeBlockHazardsImpl(s string, mode blockHazardsMode) string {
	if s == "" {
		return s
	}
	// Fold Unicode separators U+2028, U+2029, U+0085 NEL to \n before
	// line splitting. These are not CM §2.2 line endings, so NormalizeBreaks
	// doesn't touch them; in block context we treat them as paragraph-
	// internal breaks.
	s = foldUnicodeSeparators(s)

	// <gno-button /> is an inline tag: it renders wherever its `<` sits
	// (after a list or quote marker, NBSP, mid-line…), so every occurrence
	// is escaped, fenced lines included, since the fence tracker can see
	// fenced code where goldmark does not (a fence line inside an HTML
	// block or a list item). This runs before the bracket walker, which
	// must see the backslash: added after it, the backslash would break a
	// pointy link destination `[a](<gno-button x>)` the walker kept as a
	// link, and `[a]` would then bind to a realm reference definition.
	s = escapeGnoButtonTags(s)

	escapeLeader := mode&modeEscapeLineLeader != 0
	escapeSetext := mode&modeEscapeSetext != 0
	escapePipe := mode&modeEscapePipe != 0

	// Rich mode keeps list markers, so a fence may sit in a list item,
	// where goldmark ends it at the first non-blank line indented less
	// than the item's content. Strict mode escapes list markers, so its
	// fences are always document-level. This runs before both passes
	// below: the bracket walker deletes link reference definitions, so a
	// line that ends a fence by its indent may be gone by the time the
	// line loop runs.
	if !escapeLeader {
		s = closeFencesAtDedent(s)
	}

	// Pass 1+2: bracket walker. Finds inline link / image / LRD / fence
	// spans on the whole input, then escapes any unescaped `[` / `]`
	// outside those spans, and deletes LRD spans entirely. Subsumes the
	// previous per-line LRD strip and ref-link-use escape.
	walked := escapeBracketsOutsideLinks(s)
	if !escapeLeader && walked != s && leadingContent(walked) != leadingContent(s) {
		walked = escapeLeadingSetext(walked)
	}
	s = walked

	var out strings.Builder
	out.Grow(len(s) + 16)

	lines := strings.Split(s, "\n")
	trailingNewline := strings.HasSuffix(s, "\n")
	if trailingNewline {
		lines = lines[:len(lines)-1] // strip artifact of split
	}

	var (
		inFence      bool
		fenceChar    byte
		fenceLen     int
		fenceOpen    string // the opener's indent and fence run, reused as its closer
		prevNonBlank bool
		// prevParagraph: the previous line is paragraph text, which an
		// empty list item cannot interrupt. A fence or indented code is
		// not, so strict mode still escapes `-` alone after one: a list
		// there would let a fence end, unseen, at a dedented line.
		prevParagraph bool
	)
	// HTML blocks of CM §4.6 types 6 and 7 run to the next blank line,
	// so a fence line inside one is HTML to goldmark and a fence opener
	// to the fence tracker, which then auto-closes a fence goldmark never
	// opened: that closer opens one over the realm's chrome. Such an
	// opener is escaped like types 1-5, so goldmark reads the fence too.
	// Openers with no fence line before the next blank line are left
	// alone: gnoweb drops their HTML, and escaping would show it.
	// htmlBlockHidesFence reports whether a fence line follows lines[idx]
	// before the next blank line. Callers ask about increasing idx, so
	// each run of non-blank lines is scanned once for its last fence line.
	scanEnd, lastFence := 0, -1
	htmlBlockHidesFence := func(idx int) bool {
		if idx >= scanEnd {
			lastFence = -1
			for scanEnd = idx + 1; scanEnd < len(lines) && strings.TrimLeft(lines[scanEnd], " \t") != ""; scanEnd++ {
				if _, _, _, ok := parseFenceOpener(lines[scanEnd]); ok {
					lastFence = scanEnd
				}
			}
		}
		return lastFence > idx
	}

	for idx, line := range lines {
		writeNL := idx < len(lines)-1 || trailingNewline

		// Extension delimiters: a backslash before the `<` makes it a
		// CM §2.4 inline escape, so neither a gno-* block parser nor the
		// Type-7 HTML block detection sees a tag (a leading space would not
		// do: the parsers call util.TrimLeftSpace). This neutralizes any
		// unescaped <gno-…> or </gno-…> tag at block start (line-start,
		// indented, or after list/quote container markers), except
		// <gno-icon /> which is allowed inside list items and blockquotes.
		// Fenced lines included, as for <gno-button />: the fence tracker
		// cannot follow goldmark into every container, so a line it counts
		// as code may be read at block start. The cost is a visible
		// backslash in code that shows such a tag.
		line = escapeGnoExtDelimiters(line)

		if inFence {
			out.WriteString(line)
			if writeNL {
				out.WriteByte('\n')
			}
			if isCloseFence(line, fenceChar, fenceLen) {
				inFence = false
			}
			prevNonBlank = line != ""
			prevParagraph = false
			continue
		}

		// CM §4.6 HTML block types 1-5: prefix with backslash so the
		// leading `<` becomes a CM §2.4 inline escape and goldmark's
		// HTML block parser (which requires the first non-whitespace
		// char to be `<`) refuses to open. Types 1-5 are the
		// blank-line-NON-terminating shapes (`<script>`, `<pre>`,
		// `<style>`, `<textarea>`, `<!--`, `<?…?>`, `<!DOCTYPE…>`,
		// `<![CDATA[…]]>`) — without this defense user content opening
		// any of them would consume realm chrome appended afterward
		// (until a type-specific close token or EOF). Types 6 and 7
		// close on a blank line, so sanitize.BlockRich's "\n\n"
		// envelope already bounds them; they are escaped only where
		// they would hide a fence line (see htmlBlockHidesFence).
		// Fires unconditionally in both strict and Rich modes — this
		// is a security defense, not stylistic.
		if isHTMLBlockType1to5Opener(line) || mayOpenHTMLBlock(line) && htmlBlockHidesFence(idx) {
			out.WriteByte('\\')
			out.WriteString(line)
			if writeNL {
				out.WriteByte('\n')
			}
			prevNonBlank, prevParagraph = true, true
			continue
		}

		// Setext underline (only if previous line was non-blank, and
		// the strict mode is enabled).
		if escapeSetext && prevNonBlank && isSetextUnderline(line) {
			out.WriteByte('\\')
			out.WriteString(line)
			if writeNL {
				out.WriteByte('\n')
			}
			prevNonBlank, prevParagraph = true, true
			continue
		}

		// Block markers, then fence tracking, which runs in both modes.
		// `escapeLeader` gates the doc-spoof markers (#, >, list, HR)
		// and `escapePipe` gates the GFM table-row `|` escape; both are
		// on in strict mode and off in Rich.
		out.WriteString(escapeLineLeader(line, escapeLeader, escapePipe, !prevParagraph))
		if writeNL {
			out.WriteByte('\n')
		}
		fc, fl, indent, opens := parseFenceOpener(line)
		if opens {
			inFence, fenceChar, fenceLen = true, fc, fl
			fenceOpen = line[:indent+fl]
		}
		prevNonBlank = line != ""
		// An indented line continues a paragraph; after anything else it
		// is indented code.
		prevParagraph = !opens && strings.TrimLeft(line, " \t") != "" &&
			(prevParagraph || !isIndentedCode(line))
	}

	// Auto-close any open code fence at end-of-input, at the opener's
	// column: at column 0 the closer would end a list item holding the
	// fence and open a new fence over the realm's chrome.
	if inFence {
		if out.Len() > 0 && out.String()[out.Len()-1] != '\n' {
			out.WriteByte('\n')
		}
		out.WriteString(fenceOpen)
		out.WriteByte('\n')
	}

	return out.String()
}

// mayOpenHTMLBlock reports whether line, past 0-3 spaces, starts an HTML
// open or close tag: `<` or `</` and an ASCII letter. That covers every
// opener of CM §4.6 HTML block types 6 and 7, and more: escaping a line
// goldmark would not open a block on only shows its tag as text.
func mayOpenHTMLBlock(line string) bool {
	i := 0
	for i < 3 && i < len(line) && line[i] == ' ' {
		i++
	}
	if i >= len(line) || line[i] != '<' {
		return false
	}
	i++
	if i < len(line) && line[i] == '/' {
		i++
		for i < len(line) && line[i] == ' ' { // goldmark's `</[ ]*`
			i++
		}
	}
	return i < len(line) && isASCIIAlpha(line[i])
}

// foldUnicodeSeparators replaces U+2028, U+2029 (3-byte UTF-8 starting
// with 0xE2 0x80) and U+0085 NEL (2-byte UTF-8 0xC2 0x85) with '\n'.
func foldUnicodeSeparators(s string) string {
	if !containsAnyByte(s, 0xe2, 0xc2) {
		return s
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		r, sz := utf8.DecodeRuneInString(s[i:])
		if r == 0x2028 || r == 0x2029 || r == 0x0085 {
			out = append(out, '\n')
			i += sz
			continue
		}
		out = append(out, s[i:i+sz]...)
		i += sz
	}
	return string(out)
}

// hasGnoIconPrefix reports whether s starts with "gno-icon" case-insensitively,
// followed by a tag delimiter (whitespace, '/', '>', or end of string).
func hasGnoIconPrefix(s string) bool {
	const prefix = "gno-icon"
	if !hasCaseInsensitivePrefix(s, prefix) {
		return false
	}
	if len(s) == len(prefix) {
		return true
	}
	c := s[len(prefix)]
	return c == ' ' || c == '\t' || c == '/' || c == '>'
}

// parseContainerPrefix skips leading indentation and CommonMark container
// markers: blockquotes (>) and bullet/ordered list items (-, *, +, 1., 1)).
// It returns the byte offset where the block content starts, and whether
// any container marker was consumed. Unlike escapeLineLeader it skips
// indentation of any width: a tag it lands on inside indented code only
// gains a visible backslash.
func parseContainerPrefix(line string) (int, bool) {
	i := 0
	hasContainer := false
	for i < len(line) {
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		if i >= len(line) {
			break
		}
		if line[i] == '>' {
			hasContainer = true
			i++
			continue
		}
		if end, ok := listMarkerEnd(line, i); ok {
			hasContainer = true
			i = end
			continue
		}
		break
	}
	return i, hasContainer
}

// listMarkerEnd reports whether a CommonMark list marker (`-`, `*`, `+`,
// or 1-9 digits followed by `.` or `)`) starts at line[i] and is followed
// by a space, a tab, or the end of the line (an empty item), and returns
// the index just past the marker.
func listMarkerEnd(line string, i int) (int, bool) {
	if i >= len(line) {
		return 0, false
	}
	end := i + 1
	switch c := line[i]; {
	case c == '-' || c == '*' || c == '+':
	case c >= '0' && c <= '9':
		j := i
		for j < len(line) && j-i < 9 && line[j] >= '0' && line[j] <= '9' {
			j++
		}
		if j >= len(line) || (line[j] != '.' && line[j] != ')') {
			return 0, false
		}
		end = j + 1
	default:
		return 0, false
	}
	if end < len(line) && line[end] != ' ' && line[end] != '\t' {
		return 0, false
	}
	return end, true
}

// escapeGnoExtDelimiters recognises any gnoweb structural-extension delimiter
// shape via the open/close `<gno-...>` / `</gno-...>` prefixes where a block
// can open (at line start, after indentation, or after container markers like
// `>`, `-`, `*`, `+`, `1.`, `1)`) and prefixes the unescaped `<` with a
// backslash so it becomes a CM §2.4 inline escape.
//
// The wildcard is intentionally over-permissive: a malformed line like
// `<gno-x asdf` still trips it, which is fine — the only effect is
// that the tag gets an escaping backslash prepended (rendered as a
// literal `<` per CM §2.4). Future extensions (`<gno-card>`,
// `<gno-foreign>`, `<gno-frame>`, anything later) auto-cover without
// needing a sanitize-side update.
//
// Match is case-INsensitive (`<GNO-Card>`, `<Gno-COLUMNS>`, etc. all
// trip). Go's html.Tokenizer (used by the extension block parsers in
// gnoweb at ext_columns.go, ext_alert.go, etc.) lowercases tag names
// before the per-extension matcher runs, so an uppercase or mixed-
// case opener still opens the block. The sanitizer therefore must
// match the same byte-shape envelope the parsers do.
//
// A tag after a backslash is not at block start, since
// parseContainerPrefix stops at the backslash, so `\<gno-card>` is left
// intact and escaping stays idempotent. Mid-line tags (e.g.
// `<gno-icon />`) are not at block start either and remain unescaped.
// <gno-icon /> is on the allow-list of extensions permitted in user
// content, so its openers are not escaped when placed inside list items
// or blockquotes, while at line-start without a container they are
// escaped like any other <gno-…> tag.
func escapeGnoExtDelimiters(line string) string {
	pos, hasContainer := parseContainerPrefix(line)
	if pos >= len(line) || line[pos] != '<' {
		return line
	}
	rest := line[pos+1:]
	isClose := strings.HasPrefix(rest, "/")
	if !hasCaseInsensitivePrefix(strings.TrimPrefix(rest, "/"), "gno-") ||
		!isClose && hasContainer && hasGnoIconPrefix(rest) {
		return line
	}
	return line[:pos] + "\\" + line[pos:]
}

// gnoButtonTag is matched case-insensitively, as gnoweb matches it.
const gnoButtonTag = "<gno-button"

// escapeGnoButtonTags backslash-escapes the `<` of every `<gno-button` in
// line that is not already escaped, so escaping stays idempotent. It does not
// try to spare code spans: whether a backtick opens one depends on goldmark's
// inline precedence (raw HTML, comments, link destinations and titles, spans
// across lines), which a line scan cannot model, and a guess that leaves a
// tag live is a bypass. Inside a real code span the backslash shows.
func escapeGnoButtonTags(line string) string {
	if strings.IndexByte(line, '<') < 0 {
		return line
	}
	var out []byte
	last := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\\':
			i++ // the next byte is escaped
		case '<':
			if hasCaseInsensitivePrefix(line[i:], gnoButtonTag) {
				if out == nil {
					out = make([]byte, 0, len(line)+8)
				}
				out = append(append(out, line[last:i]...), '\\')
				last = i
			}
		}
	}
	if out == nil {
		return line
	}
	return string(append(out, line[last:]...))
}

// isHTMLBlockType1to5Opener reports whether line opens a CommonMark
// §4.6 HTML block of type 1, 2, 3, 4, or 5 — the types that do NOT
// close on a blank line. Types 6 and 7 close on a blank line per
// goldmark's `Continue` (parser/html_block.go), so the leading +
// trailing "\n\n" envelope in sanitize.BlockRich already bounds them;
// mayOpenHTMLBlock covers them where they would hide a fence line.
//
// Detection mirrors goldmark's regexes at parser/html_block.go:79-92
// (case-insensitive Type 1 tag name; case-sensitive Types 2/3/4/5;
// ASCII space-only indent of 0-3 columns — tabs are deliberately NOT
// allowed since goldmark uses `[ ]{0,3}` literal).
//
// Type 4 uses `[A-Z]` (one uppercase letter) where goldmark's regex
// is `[A-Z]+` — equivalent for opener detection because any line
// goldmark would accept under `+` also satisfies the single-letter
// check.
func isHTMLBlockType1to5Opener(line string) bool {
	// 0-3 ASCII-space indent.
	i := 0
	for i < 3 && i < len(line) && line[i] == ' ' {
		i++
	}
	if i >= len(line) || line[i] != '<' {
		return false
	}
	rest := line[i+1:]
	if len(rest) == 0 {
		return false
	}
	// Type 2: <!--
	if strings.HasPrefix(rest, "!--") {
		return true
	}
	// Type 5: <![CDATA[ (case-sensitive)
	if strings.HasPrefix(rest, "![CDATA[") {
		return true
	}
	// Type 4: <![A-Z]
	if len(rest) >= 2 && rest[0] == '!' && rest[1] >= 'A' && rest[1] <= 'Z' {
		return true
	}
	// Type 3: <?
	if rest[0] == '?' {
		return true
	}
	// Type 1: <(script|pre|style|textarea) followed by \s, >, /, or EOL.
	for _, name := range [...]string{"script", "pre", "style", "textarea"} {
		if hasCaseInsensitivePrefix(rest, name) {
			after := rest[len(name):]
			if len(after) == 0 {
				return true
			}
			c := after[0]
			if c == ' ' || c == '\t' || c == '\f' || c == '>' || c == '/' { // goldmark's `\s`
				return true
			}
		}
	}
	return false
}

// hasBacktickBeforeNewline reports whether s[from:] contains a `
// before the next `\n` or EOF. Used to enforce CM §4.5: a backtick
// fence opener whose info string contains another backtick does NOT
// open a fence. parseFenceOpener, which every fence check in this file
// goes through, is its only caller.
func hasBacktickBeforeNewline(s string, from int) bool {
	for i := from; i < len(s) && s[i] != '\n'; i++ {
		if s[i] == '`' {
			return true
		}
	}
	return false
}

// hasCaseInsensitivePrefix reports whether s begins with prefix using
// ASCII-only case folding (A-Z → a-z). prefix MUST be lowercase ASCII;
// Type 1 tag names (`script`, `pre`, `style`, `textarea`) all qualify.
// No Unicode case folding — CM's HTML block 1 names are ASCII-only.
func hasCaseInsensitivePrefix(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != prefix[i] {
			return false
		}
	}
	return true
}

// isSetextUnderline reports whether line is shaped like ^ {0,3}=+[ \t]*$
// or ^ {0,3}-+[ \t]*$. Only valid following a non-blank line.
func isSetextUnderline(line string) bool {
	i := 0
	for i < len(line) && i < 3 && line[i] == ' ' {
		i++
	}
	if i >= len(line) {
		return false
	}
	marker := line[i]
	if marker != '=' && marker != '-' {
		return false
	}
	for i < len(line) && line[i] == marker {
		i++
	}
	for i < len(line) {
		if line[i] != ' ' && line[i] != '\t' {
			return false
		}
		i++
	}
	return true
}

// parseFenceOpener reports whether line opens a CommonMark §4.5 fenced code
// block. An opening fence begins with 0-3 spaces of indentation, followed
// by at least 3 backticks or tildes. For backtick fences, the info string
// must not contain another backtick.
// Returns (fenceChar, fenceLen, indent, ok).
func parseFenceOpener(line string) (byte, int, int, bool) {
	i := 0
	for i < len(line) && i < 3 && line[i] == ' ' {
		i++
	}
	if i >= len(line) {
		return 0, 0, 0, false
	}
	c := line[i]
	if c != '`' && c != '~' {
		return 0, 0, 0, false
	}
	j := i
	for j < len(line) && line[j] == c {
		j++
	}
	fenceLen := j - i
	if fenceLen < 3 {
		return 0, 0, 0, false
	}
	// CM §4.5: backtick fences with a backtick in the info string do NOT open.
	if c == '`' && hasBacktickBeforeNewline(line, j) {
		return 0, 0, 0, false
	}
	return c, fenceLen, i, true
}

// isNonBlankIndentedLess reports whether line is non-blank (contains at least
// one non-whitespace character) and is preceded by fewer than minIndent spaces.
func isNonBlankIndentedLess(line string, minIndent int) bool {
	i := 0
	for i < len(line) && i < minIndent && line[i] == ' ' {
		i++
	}
	if i >= minIndent {
		return false
	}
	if i < len(line) && line[i] == '\t' {
		return false
	}
	for j := i; j < len(line); j++ {
		if line[j] != ' ' && line[j] != '\t' && line[j] != '\r' && line[j] != '\n' {
			return true
		}
	}
	return false
}

// nextAt returns the index of the first pat in s at or after from, or
// len(s). at is the previous answer, kept while it is not behind from,
// so a caller moving forward searches each byte once.
func nextAt(s, pat string, at, from int) int {
	if at >= from {
		return at
	}
	if i := strings.Index(s[from:], pat); i >= 0 {
		return from + i
	}
	return len(s)
}

// isIndentedCode reports whether line is non-blank and indented 4 or
// more columns, a tab advancing to the next multiple of 4 (CM §2.2).
func isIndentedCode(line string) bool {
	col := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case ' ':
			col++
		case '\t':
			col += 4 - col%4
		default:
			return col >= 4
		}
	}
	return false
}

// leadingContent returns the first non-blank line of s without its
// indentation, or "".
func leadingContent(s string) string {
	s = strings.TrimLeft(s, " \t\n")
	if before, _, ok := strings.Cut(s, "\n"); ok {
		return before
	}
	return s
}

// escapeLeadingSetext escapes a setext underline that is the first
// non-blank line, by the rule sanitize.BlockRich applies before calling
// this native. A definition the bracket walker deletes can leave such a
// line first, which that rule would otherwise only catch on a second
// pass, so it runs only when the walker changed the first line.
func escapeLeadingSetext(s string) string {
	for pos := 0; pos < len(s); {
		i := pos
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			return s
		}
		if s[i] == '\n' {
			pos = i + 1
			continue
		}
		if i-pos > 3 || s[i] != '=' && s[i] != '-' {
			return s
		}
		j := i + 1
		for j < len(s) && s[j] == s[i] {
			j++
		}
		for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
			j++
		}
		if j < len(s) && s[j] != '\n' {
			return s
		}
		return s[:i] + "\\" + s[i:]
	}
	return s
}

// closeFencesAtDedent ends every fence at the first non-blank line
// indented less than its opener, by writing a closer at the opener's
// column before that line. In a list item goldmark ends the fence there
// and parses the line at document level; at document level the line
// would stay in the fence. The written closer ends the fence in both
// readings, so later passes need not know which one applies. A closer
// indented less than its opener moves to the opener's column instead:
// left where it is, it would end a list item and open a new fence.
//
// Two more fence lines are read differently with and without a list
// item, and are escaped so that neither reading opens a fence there:
//
//   - The first closer for a fence this function closed at a dedent.
//     Both readings now see the fence closed, so that closer would open
//     a new one and turn the rest of the input into code.
//   - A closer at 2-3 spaces after a fence line indented 4 or more
//     columns, with no line at column 0-1 between them. That fence line
//     is indented code at document level but can open a fence in a list
//     item, which the closer then ends; at document level the closer
//     would instead open a fence that runs over what follows.
func closeFencesAtDedent(s string) string {
	if !strings.Contains(s, "```") && !strings.Contains(s, "~~~") {
		return s
	}
	var (
		out       strings.Builder // holds s[:copied] once something changes
		copied    int
		inFence   bool
		fenceChar byte
		fenceLen  int
		fenceOpen string   // the opener's indent and fence run
		bt, tl    = -1, -1 // next "```" and "~~~" found so far

		// orphan: closer shape of a fence closed at a dedent.
		orphanChar byte
		orphanLen  int
		// deep: a fence-shaped line indented 4+ columns, at deepEnd.
		// deepScan is how far s was checked for a column 0-1 line.
		deepChar         byte
		deepLen, deepEnd int
		deepScan         int
	)
	for ls, next := 0, 0; ls < len(s); ls = next {
		if !inFence || len(fenceOpen) == fenceLen {
			// Only a line holding a fence run can open a fence, or close
			// one opened at column 0, which no line sits left of: jump to
			// the next one. Each pattern is searched forward only once.
			bt, tl = nextAt(s, "```", bt, ls), nextAt(s, "~~~", tl, ls)
			run := min(bt, tl)
			if run == len(s) {
				break
			}
			ls += strings.LastIndexByte(s[ls:run], '\n') + 1
		}
		next = nextLineStart(s, ls, len(s))
		line := s[ls:next]
		if next > ls && s[next-1] == '\n' {
			line = s[ls : next-1]
		}
		if inFence {
			indent := len(fenceOpen) - fenceLen
			closes := isCloseFence(line, fenceChar, fenceLen)
			if !isNonBlankIndentedLess(line, indent) {
				inFence = !closes
				continue
			}
			inFence = false
			out.WriteString(s[copied:ls])
			copied = ls
			if closes {
				out.WriteString(fenceOpen[:indent])
				copied += len(line) - len(strings.TrimLeft(line, " "))
				continue
			}
			out.WriteString(fenceOpen)
			out.WriteByte('\n')
			orphanChar, orphanLen = fenceChar, fenceLen
		}
		if deepChar != 0 && deepScan < ls {
			if endsListItem(s, max(deepScan, deepEnd), ls) {
				deepChar = 0
			}
			deepScan = ls
		}
		cols, fc, fl, closer := fenceLineShape(line)
		if fl == 0 {
			continue
		}
		escape := false
		if cols >= 4 {
			switch {
			case deepChar == 0:
				deepChar, deepLen, deepEnd = fc, fl, next
				deepScan = next
			case closer && fc == deepChar && fl >= deepLen:
				deepChar = 0 // closes the fence a list item would open
			}
			continue
		}
		if closer && orphanChar != 0 && fc == orphanChar && fl >= orphanLen {
			escape = true
		}
		if closer && cols >= 2 && deepChar != 0 && fc == deepChar && fl >= deepLen {
			escape = true
		}
		orphanChar, deepChar = 0, 0
		if escape {
			out.WriteString(s[copied:ls])
			i := len(line) - len(strings.TrimLeft(line, " "))
			out.WriteString(line[:i])
			for ; i < len(line) && line[i] == fc; i++ {
				out.WriteByte('\\')
				out.WriteByte(fc)
			}
			copied = ls + i
			continue
		}
		if fc, fl, indent, ok := parseFenceOpener(line); ok {
			inFence, fenceChar, fenceLen = true, fc, fl
			fenceOpen = line[:indent+fl]
		}
	}
	if out.Len() == 0 {
		return s
	}
	out.WriteString(s[copied:])
	return out.String()
}

// fenceLineShape reads line as a fence line: its indent in columns (a
// tab advancing to the next multiple of 4), the fence character and run
// length, and whether it is shaped like a closer (nothing but whitespace
// after the run). fl is 0 when the line holds no fence run of 3 or more,
// or is a backtick run whose info string has a backtick (CM §4.5).
func fenceLineShape(line string) (cols int, fc byte, fl int, closer bool) {
	i := 0
	for ; i < len(line); i++ {
		if line[i] == ' ' {
			cols++
		} else if line[i] == '\t' {
			cols += 4 - cols%4
		} else {
			break
		}
	}
	if i == len(line) || line[i] != '`' && line[i] != '~' {
		return cols, 0, 0, false
	}
	fc = line[i]
	j := i
	for j < len(line) && line[j] == fc {
		j++
	}
	if j-i < 3 || fc == '`' && hasBacktickBeforeNewline(line, j) {
		return cols, 0, 0, false
	}
	return cols, fc, j - i, strings.Trim(line[j:], " \t") == ""
}

// endsListItem reports whether s[from:to] holds a non-blank line that
// starts at column 0 or 1, before any list item's content: such a line
// ends every list item open above it (a fence in an item takes no lazy
// continuation lines). from must be a line start.
func endsListItem(s string, from, to int) bool {
	for ls := from; ls < to; ls = nextLineStart(s, ls, to) {
		i := ls
		if i < to && s[i] == ' ' {
			i++
		}
		if i < to && s[i] != ' ' && s[i] != '\t' && s[i] != '\n' {
			return true
		}
	}
	return false
}

// escapeLineLeader escapes a single line-leading block marker by
// prefixing it with \.
//
// The `escapeLeader` flag gates the doc-spoof markers (#, >, list,
// HR); when false, those markers are preserved verbatim. The
// `escapePipe` flag gates the GFM table-row `|` escape; when false,
// line-leading `|` is preserved so user content can render as a
// table. Code fences are legitimate user content and are never
// escaped; the caller tracks them with parseFenceOpener.
//
// emptyItemStarts reports whether an empty list item on this line would
// start a list, which it cannot do in the middle of a paragraph.
// Escaping one there would change paragraph text such as the `1)` that
// ends a link destination on the line before.
func escapeLineLeader(line string, escapeLeader, escapePipe, emptyItemStarts bool) string {
	i := 0
	for i < len(line) && i < 3 && line[i] == ' ' {
		i++
	}
	if i >= len(line) {
		return line
	}
	if escapeLeader {
		// List marker: the backslash goes before a bullet, or between
		// an ordered marker's digits and its delimiter.
		if end, ok := listMarkerEnd(line, i); ok && (emptyItemStarts || strings.TrimLeft(line[end:], " \t") != "") {
			return line[:end-1] + "\\" + line[end-1:]
		}
	}
	c := line[i]
	switch c {
	case '#':
		// ATX heading: # to ###### followed by space, EOL, or tab
		if escapeLeader {
			j := i
			for j < len(line) && j-i < 6 && line[j] == '#' {
				j++
			}
			if j-i >= 1 && j-i <= 6 && (j == len(line) || line[j] == ' ' || line[j] == '\t') {
				return line[:i] + "\\" + line[i:]
			}
		}
	case '>':
		if escapeLeader {
			return line[:i] + "\\" + line[i:]
		}
	case '-', '*', '_':
		// Thematic break: 3+ of -, *, or _ optionally separated by spaces.
		if escapeLeader && isThematicBreak(line, i) {
			return line[:i] + "\\" + line[i:]
		}
	case '|':
		// GFM table-row line leader. gnoweb loads its GFM table
		// extension, md.ExtTable (see render_config.go), so a line-leading
		// `|` followed by a delimiter line forms a real table.
		// Block escapes that leader, which does not keep every table
		// out of user content. BlockRich preserves them so authors can
		// compose tables.
		if escapePipe {
			return line[:i] + "\\" + line[i:]
		}
	}
	return line
}

func isThematicBreak(line string, start int) bool {
	c := line[start]
	if c != '-' && c != '*' && c != '_' {
		return false
	}
	count := 0
	for i := start; i < len(line); i++ {
		if line[i] == c {
			count++
		} else if line[i] != ' ' && line[i] != '\t' {
			return false
		}
	}
	return count >= 3
}

// isCloseFence reports whether line is a valid close fence for the
// current open fence (same char, length >= open, optional trailing
// whitespace, leading whitespace <= 3).
func isCloseFence(line string, fenceChar byte, fenceLen int) bool {
	i := 0
	for i < len(line) && i < 3 && line[i] == ' ' {
		i++
	}
	count := 0
	for i < len(line) && line[i] == fenceChar {
		count++
		i++
	}
	if count < fenceLen {
		return false
	}
	for i < len(line) {
		if line[i] != ' ' && line[i] != '\t' {
			return false
		}
		i++
	}
	return true
}

// containsAnyByte reports whether s contains any of the given bytes.
// Byte-level (not rune-level) — required for UTF-8 lead-byte fast paths.
func containsAnyByte(s string, bs ...byte) bool {
	for i := 0; i < len(s); i++ {
		if slices.Contains(bs, s[i]) {
			return true
		}
	}
	return false
}

// ---------- escapeBracketsOutsideLinks (replaces escapeRefLinkUse + isLRDDefinition) ----------
//
// Two-pass walker:
//   Pass 1: find spans for inline links [text](url), images ![alt](src),
//     LRD definitions [label]: url [title], and fenced code regions. Multi-
//     line and backslash-aware.
//   Pass 2: rewrite bytes — encode entity references in link/image URLs,
//     preserve fence spans, delete LRD spans, and escape any unescaped `[` / `]`
//     outside spans (with backslash-parity tracking).
//
// Closes three previously-documented residuals:
//   1. Shortcut-ref `[label]` collision with realm-emitted LRDs (both
//      brackets now escaped → literal text)
//   2. Multi-line LRD evasion `[lab\nel]: url` (label spans newlines)
//   3. False-positive over-strip `[label\]: url` (escape-aware `]` scan)

type spanKind byte

const (
	spanLink  spanKind = iota // [text](url) or ![alt](src) — encode entity refs in destination
	spanLRD                   // [label]: url ["title"] — delete entirely
	spanFence                 // fenced code block — preserve (opaque)
)

type bracketSpan struct {
	start, end       int // [start, end) half-open byte indices
	urlStart, urlEnd int // destination bounds for spanLink
	kind             spanKind
}

// findBracketSpans is pass 1 of the bracket walker. Returns sorted,
// non-overlapping spans.
func findBracketSpans(s string) []bracketSpan {
	var spans []bracketSpan
	i := 0
	atLineStart := true
	// nextClose is the byte index of the next `]` at or after i, or
	// len(s) if no `]` remains. Maintained lazily — we only need to
	// recompute it when i catches up. Used to short-circuit
	// scanLinkText on pathological input like `[[[[…` with no closer,
	// where every `[` would otherwise force a fresh forward walk to
	// the next blank line or EOF (O(n²) total). With this check,
	// each `[` either has a `]` ahead and we run the real scan, or
	// no `]` remains and we skip the scan in O(1).
	nextClose := strings.IndexByte(s, ']')
	if nextClose < 0 {
		nextClose = len(s)
	}
	// scanBudget bounds the *total* work scanLinkText can do across all
	// `[`s in this input, defending against the `[[[[…]]]]` shape where
	// every `[` could otherwise force a depth-balanced walk across most
	// of the input. 8×len(s) leaves plenty of headroom for legitimate
	// content (real links are short and rare relative to input size)
	// while capping worst-case work at O(n).
	scanBudget := 8 * len(s)
	interruptAt := -1
	// A link or definition never spans a fence-shaped line: the fence
	// ends goldmark's paragraph first. Keeping such a span would hide the
	// fence from this walker while the line loop and goldmark open it.
	fenceLines := fenceLineFinder{s: s}
	// A link or definition never spans a line shaped like a link reference
	// definition: such a line can define a link for the whole page (e.g.
	// when following an ATX heading, thematic break, setext underline, or
	// blank line), and keeping such a span would hide the definition from
	// this walker while goldmark registers it.
	lrdLines := lrdLineFinder{s: s}
	for i < len(s) {
		// Advance nextClose past i if needed.
		if nextClose < i {
			rel := strings.IndexByte(s[i:], ']')
			if rel < 0 {
				nextClose = len(s)
			} else {
				nextClose = i + rel
			}
		}
		// Fence open (0-3 lead spaces, ≥3 backticks or tildes)?
		// parseFenceOpener stops at the newline, so it reads the line
		// in place and rejects any other line within 4 bytes.
		if atLineStart {
			if fc, fl, _, ok := parseFenceOpener(s[i:]); ok {
				bodyStart := nextLineStart(s, i, len(s))
				end := findFenceClose(s, bodyStart, fc, fl)
				spans = appendFenceSpans(spans, s, i, bodyStart, end)
				i = end
				atLineStart = (end > 0 && end <= len(s) && s[end-1] == '\n')
				continue
			}
		}

		c := s[i]
		if c == '\\' && i+1 < len(s) {
			// Escaped byte — consume both. A backslash before a newline
			// is a hard line break, so the next line still starts a line.
			atLineStart = s[i+1] == '\n'
			i += 2
			continue
		}
		if c == '\n' {
			atLineStart = true
			i++
			continue
		}
		// Try inline link / image / LRD at this `[` or `![`
		if c == '[' || (c == '!' && i+1 < len(s) && s[i+1] == '[') {
			start := i
			openOff := 0
			if c == '!' {
				openOff = 1
			}
			if nextClose >= len(s) {
				// No `]` remains anywhere ahead; scanLinkText will fail.
				// Skip the scan to keep the walker linear-time even on
				// pathological unclosed-bracket input.
				i++
				atLineStart = false
				continue
			}
			textEnd, ok := scanLinkText(s, i+openOff, &scanBudget)
			if !ok {
				i++
				atLineStart = false
				continue
			}
			// textEnd points at the closing `]`. Next byte determines what kind.
			if textEnd+1 < len(s) && s[textEnd+1] == '(' && c != '!' || // [text](url) — link
				textEnd+1 < len(s) && s[textEnd+1] == '(' && c == '!' { // ![alt](src) — image
				end, urlStart, urlEnd, ok := scanLinkURL(s, textEnd+2, &scanBudget)
				if ok && fenceLines.after(start) >= end && lrdLines.after(start) >= end {
					spans = append(spans, bracketSpan{start: start, end: end, urlStart: urlStart, urlEnd: urlEnd, kind: spanLink})
					i = end
					atLineStart = false
					continue
				}
			}
			// LRD candidate: [label]: url …  (only when `!` not prefixing AND only if line starts at line-start position)
			if c == '[' && atLineStartAt(s, start) {
				if end, ok := scanLRDTail(s, textEnd+1, &scanBudget, &interruptAt); ok && fenceLines.after(start) >= end && lrdLines.after(start) >= end {
					// Delete the definition's indent with it: left behind,
					// it would indent the line after the definition.
					for start > 0 && s[start-1] == ' ' {
						start--
					}
					spans = append(spans, bracketSpan{start: start, end: end, kind: spanLRD})
					i = end
					atLineStart = (end > 0 && s[end-1] == '\n')
					continue
				}
			}
			// Not a link, image, or LRD — advance past the `[` only
			i++
			atLineStart = false
			continue
		}
		// Any other byte, indentation included: parseFenceOpener takes
		// the indent itself, so the fence check runs once per line.
		atLineStart = false
		i++
	}
	return spans
}

// atLineStartAt reports whether byte index pos is at column 0-3 of a line
// (i.e. preceded only by 0-3 spaces since the last `\n` or start-of-input).
func atLineStartAt(s string, pos int) bool {
	// Walk back to find newline or start
	j := pos - 1
	spaces := 0
	for j >= 0 && s[j] == ' ' {
		spaces++
		if spaces > 3 {
			return false
		}
		j--
	}
	return j < 0 || s[j] == '\n'
}

// findFenceClose returns the byte index AFTER the closing fence line, or
// len(s) if no close is found (treat-as-opaque-to-EOF). `from` is the byte
// index right after the open fence's line.
func findFenceClose(s string, from int, fenceChar byte, fenceLen int) int {
	i := from
	for i < len(s) {
		lineEnd := strings.IndexByte(s[i:], '\n')
		var line string
		var nextLine int
		if lineEnd < 0 {
			line = s[i:]
			nextLine = len(s)
		} else {
			line = s[i : i+lineEnd]
			nextLine = i + lineEnd + 1
		}

		if isCloseFence(line, fenceChar, fenceLen) {
			return nextLine
		}

		i = nextLine
	}
	return len(s)
}

// scanLinkText scans `[…]` starting at s[i] where s[i] == '['. Returns
// the byte index of the closing `]` (depth-balanced, escape-aware) and
// true on success. `budget` is a shared work counter — each byte
// inspected decrements it, and the scan aborts (returns false) when
// it hits zero. This caps total pass-1 scan work at O(budget) across
// all calls, bounding pathological inputs like
// `[[[[…]]]]` where every `[` would otherwise force a fresh
// depth-balanced walk across most of the input (O(n²)).
func scanLinkText(s string, i int, budget *int) (int, bool) {
	if i >= len(s) || s[i] != '[' {
		return 0, false
	}
	j := i + 1
	depth := 1
	for j < len(s) {
		if *budget <= 0 {
			return 0, false
		}
		*budget--
		c := s[j]
		if c == '\\' && j+1 < len(s) {
			j += 2
			continue
		}
		switch c {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return j, true
			}
		case '\n':
			// Single \n OK inside link text; blank line aborts. In CM §2.2
			// a line with only spaces and tabs is a blank line too.
			k := j + 1
			for k < len(s) && (s[k] == ' ' || s[k] == '\t') {
				k++
			}
			if k < len(s) && s[k] == '\n' {
				return 0, false
			}
		}
		j++
	}
	return 0, false
}

// skipSpace returns the index past the spaces, tabs and up to maxNL newlines
// (any number when negative) from s[i], each byte costing one budget step so
// no run is walked for free; ok is false once the budget runs out.
func skipSpace(s string, i, maxNL int, budget *int) (int, bool) {
	for ; i < len(s); i++ {
		if s[i] == '\n' {
			if maxNL == 0 {
				break
			}
			maxNL--
		} else if s[i] != ' ' && s[i] != '\t' {
			break
		}
		if *budget <= 0 {
			return i, false
		}
		*budget--
	}
	return i, true
}

// scanLinkURL scans `(url ["title"])` body starting AFTER the opening `(`.
// Returns the span end and destination bounds on success.
// Shares the pass-1 scan budget with scanLinkText so a caller can't
// chain `[a]([a]([a](…` (which would otherwise let scanLinkURL walk to
// EOF on every `[`, O(n²)).
func scanLinkURL(s string, i int, budget *int) (end, urlStart, urlEnd int, ok bool) {
	// Consume optional leading whitespace
	if i, ok = skipSpace(s, i, 1, budget); !ok {
		return 0, 0, 0, false
	}
	// URL body — angle-bracket form or plain
	if i < len(s) && s[i] == '<' {
		i++
		urlStart = i
		for i < len(s) {
			if *budget <= 0 {
				return 0, 0, 0, false
			}
			*budget--
			c := s[i]
			if c == '\\' && i+1 < len(s) {
				i += 2
				continue
			}
			if c == '>' {
				urlEnd = i
				i++
				break
			}
			if c == '<' {
				return 0, 0, 0, false
			}
			if c == '\n' {
				k := i + 1
				for k < len(s) && (s[k] == ' ' || s[k] == '\t') {
					k++
				}
				if k < len(s) && s[k] == '\n' {
					return 0, 0, 0, false
				}
			}
			i++
		}
	} else {
		// Plain URL with balanced parens
		urlStart = i
		urlDepth := 1
		for i < len(s) {
			if *budget <= 0 {
				return 0, 0, 0, false
			}
			*budget--
			c := s[i]
			if c == '\\' && i+1 < len(s) {
				i += 2
				continue
			}
			if c == '(' {
				urlDepth++
			} else if c == ')' {
				urlDepth--
				if urlDepth == 0 {
					return i + 1, urlStart, i, true
				}
			} else if c == ' ' || c == '\t' || c == '\n' {
				// Whitespace after URL — title or close may follow
				break
			}
			i++
		}
		urlEnd = i
	}
	// Skip whitespace before title or close; two consecutive newlines here fail the scan.
	for {
		if i, ok = skipSpace(s, i, 1, budget); !ok {
			return 0, 0, 0, false
		}
		if i == len(s) || s[i] != '\n' {
			break
		}
		if s[i-1] == '\n' {
			return 0, 0, 0, false
		}
	}
	// Optional title
	if i < len(s) && (s[i] == '"' || s[i] == '\'' || s[i] == '(') {
		closeQ := s[i]
		if closeQ == '(' {
			closeQ = ')'
		}
		i++
		for i < len(s) {
			if *budget <= 0 {
				return 0, 0, 0, false
			}
			*budget--
			c := s[i]
			if c == '\\' && i+1 < len(s) {
				i += 2
				continue
			}
			if c == closeQ {
				i++
				break
			}
			if c == '\n' {
				k := i + 1
				for k < len(s) && (s[k] == ' ' || s[k] == '\t') {
					k++
				}
				if k < len(s) && s[k] == '\n' {
					return 0, 0, 0, false
				}
			}
			i++
		}
		// Whitespace before close
		if i, ok = skipSpace(s, i, -1, budget); !ok {
			return 0, 0, 0, false
		}
	}
	if i < len(s) && s[i] == ')' {
		return i + 1, urlStart, urlEnd, true
	}
	return 0, 0, 0, false
}

// scanLRDTail scans the `: url [title]` portion of an LRD definition.
// `i` is the byte index right after the closing `]` of the label.
// Returns the byte index of the LRD region's end (after the URL or after
// the title, including a trailing newline if present) and true on success.
// Shares the pass-1 scan budget so a caller can't chain
// `[a]: u\n(x\n[b]: u\n(x\n…` (paren-title with no `)` anywhere — every
// LRD candidate would otherwise let the title scan walk to EOF, O(n²)).
// `interruptAt` holds the line start of the last block interrupt found in
// `s`, or -1, so a later candidate stops there without walking it again.
func scanLRDTail(s string, i int, budget, interruptAt *int) (int, bool) {
	// Need ':' immediately
	if i >= len(s) || s[i] != ':' {
		return 0, false
	}
	i++
	// Need ≥1 space or tab, OR a newline (LRD URL can be on the next line)
	wsStart := i
	i, ok := skipSpace(s, i, 1, budget)
	if !ok {
		return 0, false
	}
	// A destination line that opens a block (a fence, a list item…)
	// ends the paragraph first, so goldmark sees no definition here.
	if nl := strings.IndexByte(s[wsStart:i], '\n'); nl >= 0 {
		if isBlockInterrupt(s, wsStart+nl+1) {
			return 0, false
		}
	}
	if i == wsStart {
		// `:` not followed by whitespace at all — not a valid LRD
		return 0, false
	}
	// URL bytes (no whitespace unless <...> form)
	urlStart := i
	if i < len(s) && s[i] == '<' {
		i++
		for i < len(s) {
			if *budget <= 0 {
				return 0, false
			}
			*budget--
			c := s[i]
			if c == '\\' && i+1 < len(s) {
				i += 2
				continue
			}
			if c == '>' {
				i++
				break
			}
			if c == '<' || c == '\n' {
				return 0, false
			}
			i++
		}
	} else {
		for i < len(s) {
			if *budget <= 0 {
				return 0, false
			}
			*budget--
			c := s[i]
			if c == ' ' || c == '\t' || c == '\n' {
				break
			}
			if c == '\\' && i+1 < len(s) {
				i += 2
				continue
			}
			i++
		}
	}
	if i == urlStart {
		// Empty destination — not a valid LRD per CM §4.7
		return 0, false
	}
	end := i
	// Optional title: same line OR next line
	titleStart := i
	// Skip whitespace (incl. one newline). Out of budget, i stops on whitespace
	// and the title is dropped, as when the title scan below runs out.
	i, _ = skipSpace(s, i, 1, budget)
	if i < len(s) && (s[i] == '"' || s[i] == '\'' || s[i] == '(') {
		closeQ := s[i]
		if closeQ == '(' {
			closeQ = ')'
		}
		i++
		titleOK := false
		for i < len(s) {
			if *budget <= 0 {
				break
			}
			*budget--
			c := s[i]
			if c == '\\' && i+1 < len(s) {
				i += 2
				continue
			}
			if c == closeQ {
				i++
				titleOK = true
				break
			}
			if c == '\n' && i+1 < len(s) && s[i+1] == '\n' {
				break
			}
			if c == '\n' && (i+1 == *interruptAt || isBlockInterruptFn(s, i+1)) {
				*interruptAt = i + 1
				break
			}
			i++
		}
		if titleOK {
			end = i
		} else {
			// Title not closed cleanly — drop it from the span, keep URL
			i = titleStart
			end = titleStart
		}
	}
	// Consume trailing newline so the next line starts fresh. Out of budget,
	// the span ends on the whitespace where the skip stopped.
	end, ok = skipSpace(s, end, 0, budget)
	if !ok || end < len(s) && s[end] != '\n' {
		// CM §4.7: only whitespace may follow a definition on its line.
		// Deleting up to the text would also leave that text, a fence
		// say, at a column the fence trackers never saw it at. Out of
		// budget the text was never checked, so keep the line.
		return 0, false
	}
	if end < len(s) && s[end] == '\n' {
		end++
	}
	return end, true
}

// isBlockInterruptFn is isBlockInterrupt; only tests replace it, to count
// the bytes it walks.
var isBlockInterruptFn = isBlockInterrupt

// isBlockInterrupt reports whether the line beginning at byte index
// `lineStart` opens a CommonMark block-level construct that interrupts
// a paragraph (and thus also interrupts an LRD title continuation).
// Recognized markers per CM §4.5 / §4.8 / §5.1: ATX heading (`#`),
// thematic break (`---`, `***`, `___`), blockquote (`>`), list marker
// (`-`, `*`, `+`, `1.`–`9.`), fenced code (` ``` ` or `~~~`).
// Does NOT include setext underline — that's tied to the preceding
// line and doesn't apply within an LRD title scan.
func isBlockInterrupt(s string, lineStart int) bool {
	i := lineStart
	// Up to 3 leading spaces allowed
	for j := 0; j < 3 && i < len(s) && s[i] == ' '; j++ {
		i++
	}
	if i >= len(s) {
		return false
	}
	c := s[i]
	switch c {
	case '#':
		// ATX heading: `#` then space/tab/newline/EOF
		j := i
		for j < len(s) && j < i+6 && s[j] == '#' {
			j++
		}
		if j < len(s) && (s[j] == ' ' || s[j] == '\t' || s[j] == '\n') {
			return true
		}
		return j >= len(s)
	case '>':
		return true
	case '-', '*', '_':
		// Thematic break: three or more of the same char, optionally
		// separated by spaces/tabs, to end of line.
		j, count := i, 0
		for j < len(s) && s[j] != '\n' {
			if s[j] == c {
				count++
				j++
				continue
			}
			if s[j] == ' ' || s[j] == '\t' {
				j++
				continue
			}
			break
		}
		if count >= 3 && (j >= len(s) || s[j] == '\n') {
			return true
		}
		// List marker (`-` or `*`): followed by space/tab.
		if (c == '-' || c == '*') && i+1 < len(s) && (s[i+1] == ' ' || s[i+1] == '\t') {
			return true
		}
		return false
	case '+':
		if i+1 < len(s) && (s[i+1] == ' ' || s[i+1] == '\t') {
			return true
		}
		return false
	case '`', '~':
		// Fenced code, by the rule the fence trackers use.
		_, _, _, ok := parseFenceOpener(s[lineStart:])
		return ok
	}
	// Ordered list: 1–9 digits then `.` or `)` then space/tab.
	if c >= '0' && c <= '9' {
		j := i
		for j < len(s) && s[j] >= '0' && s[j] <= '9' && j-i < 9 {
			j++
		}
		if j < len(s) && (s[j] == '.' || s[j] == ')') && j+1 < len(s) && (s[j+1] == ' ' || s[j+1] == '\t' || s[j+1] == '\n') {
			return true
		}
	}
	return false
}

// rewriteWithSpans is pass 2 of the bracket walker. It walks bytes, encodes
// entity references in link/image destinations, leaves fence spans verbatim,
// deletes LRD spans, and prepends `\` to unescaped `[` / `]` outside spans.
func rewriteWithSpans(s string, spans []bracketSpan) string {
	if len(spans) == 0 && !strings.ContainsAny(s, "[]") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 16)
	spanIdx := 0
	trailingBackslashes := 0
	i := 0
	for i < len(s) {
		// Skip over a span if we're entering one
		if spanIdx < len(spans) && i == spans[spanIdx].start {
			sp := spans[spanIdx]
			spanIdx++
			if sp.kind == spanLRD {
				// Delete entirely
				i = sp.end
				trailingBackslashes = 0
				continue
			}
			if sp.kind == spanLink {
				b.WriteString(s[sp.start:sp.urlStart])
				b.WriteString(percentEncodeEntityReferences(s[sp.urlStart:sp.urlEnd]))
				b.WriteString(s[sp.urlEnd:sp.end])
			} else {
				b.WriteString(s[sp.start:sp.end])
			}
			i = sp.end
			trailingBackslashes = 0
			continue
		}
		c := s[i]
		if c == '[' || c == ']' {
			if trailingBackslashes%2 == 0 {
				// Unescaped — prepend `\`
				b.WriteByte('\\')
			}
		}
		b.WriteByte(c)
		if c == '\\' {
			trailingBackslashes++
		} else {
			trailingBackslashes = 0
		}
		i++
	}
	return b.String()
}

// nextLineStart returns the index just past the next newline in
// s[i:end], or end.
func nextLineStart(s string, i, end int) int {
	if nl := strings.IndexByte(s[i:end], '\n'); nl >= 0 {
		return i + nl + 1
	}
	return end
}

// fenceLineFinder finds fence-shaped lines for a caller that asks about
// non-decreasing positions, like nextClose does for `]`: each line is
// parsed at most once.
type fenceLineFinder struct {
	s    string
	next int // first fence-shaped line start after the last position asked; 0 before the first ask
}

// after returns the start of the first fence-shaped line that starts
// after p, or len(s).
func (f *fenceLineFinder) after(p int) int {
	if f.next > p {
		return f.next
	}
	for ls := nextLineStart(f.s, p, len(f.s)); ls < len(f.s); ls = nextLineStart(f.s, ls, len(f.s)) {
		if _, _, _, ok := parseFenceOpener(f.s[ls:]); ok {
			f.next = ls
			return ls
		}
	}
	f.next = len(f.s)
	return f.next
}

// lrdLineFinder finds lines shaped like a link reference definition for a
// caller that asks about non-decreasing positions: each line is inspected
// at most once.
type lrdLineFinder struct {
	s    string
	next int // first LRD-shaped line start after the last position asked; 0 before the first ask
}

// after returns the start of the first link-reference-definition line that
// starts after p, or len(s).
func (f *lrdLineFinder) after(p int) int {
	if f.next > p {
		return f.next
	}
	for ls := nextLineStart(f.s, p, len(f.s)); ls < len(f.s); ls = nextLineStart(f.s, ls, len(f.s)) {
		pos, _ := parseContainerPrefix(f.s[ls:])
		if q := ls + pos; q < len(f.s) && f.s[q] == '[' && opensLinkLabel(f.s, q, len(f.s)) {
			f.next = ls
			return ls
		}
	}
	f.next = len(f.s)
	return f.next
}

// appendFenceSpans adds the fence span [start, end) to spans, whose body
// begins at bodyStart, leaving out the `[` that opens a line shaped like a
// link reference definition or an alert marker so pass 2 escapes it. The fence
// tracker cannot follow goldmark into every container, and a line it counts
// as code may be read as list item text, where such a line would define a link
// for the whole page, the realm's own labels included, or as a blockquote
// containing an alert extension.
//
// A line qualifies when its content, past indentation and container
// markers, starts with a `[` that opensLinkLabel accepts, or starts with
// `[!` after a blockquote marker (`>`).
func appendFenceSpans(spans []bracketSpan, s string, start, bodyStart, end int) []bracketSpan {
	from := start
	if strings.IndexByte(s[bodyStart:end], '[') >= 0 {
		for ls := bodyStart; ls < end; ls = nextLineStart(s, ls, end) {
			pos, _ := parseContainerPrefix(s[ls:end])
			if q := ls + pos; q < end && s[q] == '[' && (opensLinkLabel(s, q, end) ||
				q+1 < end && s[q+1] == '!' && strings.IndexByte(s[ls:q], '>') >= 0) {
				spans = append(spans, bracketSpan{start: from, end: q, kind: spanFence})
				from = q + 1
			}
		}
	}
	return append(spans, bracketSpan{start: from, end: end, kind: spanFence})
}

// opensLinkLabel reports whether the `[` at s[q] is closed by an unescaped
// `]` followed by `:` before end, another `[`, or a blank line. An escaped
// `\[` stops the scan too, as this pass may have escaped it: a scan that
// stopped at `[` must stop at `\[`, or a second pass escapes more. Each
// scan stops where the next candidate's `[` starts, so the work is linear.
func opensLinkLabel(s string, q, end int) bool {
	for j := q + 1; j < end; j++ {
		switch s[j] {
		case '\\':
			if j+1 < end && s[j+1] == '[' {
				return false
			}
			j++
		case '[':
			return false
		case ']':
			return j+1 < len(s) && s[j+1] == ':'
		case '\n':
			k := j + 1
			for k < end && (s[k] == ' ' || s[k] == '\t') {
				k++
			}
			if k < end && s[k] == '\n' {
				return false
			}
		}
	}
	return false
}

// escapeBracketsOutsideLinks runs pass 1 + pass 2 over the input.
func escapeBracketsOutsideLinks(s string) string {
	spans := findBracketSpans(s)
	return rewriteWithSpans(s, spans)
}

export function debounce<P extends unknown[]>(
	func: (...args: P) => void,
	delay = 250,
): (...args: P) => void {
	let timeoutId: ReturnType<typeof setTimeout> | undefined;
	return function (this: unknown, ...args: P) {
		if (timeoutId !== undefined) clearTimeout(timeoutId);
		timeoutId = setTimeout(() => func.apply(this, args), delay);
	};
}

// Escape for $'...' bash quoting. Only \ and ' end or change the word
// there, and a newline is written \n; every other character is literal,
// and a backslash before one that is no ANSI-C escape stays in the word,
// so a ( is left as is. A ! is written \x21: interactive bash reads \' as
// closing the quotes when it scans for history expansion, so a ! after an
// apostrophe would expand there, and \x21 holds no ! to expand.
export function escapeShellSpecialChars(arg: string): string {
	return arg
		.replace(/([\\'])/g, "\\$1")
		.replace(/\n/g, "\\n")
		.replace(/!/g, "\\x21");
}

// Escape for "..." bash quoting, where only \ " $ and ` are special: a
// backslash before anything else stays in the word. A ! starts history
// expansion in an interactive shell (bash, zsh), even quoted, and no
// backslash stops it there, so it is closed out of the quotes as '!',
// which every shell reads as is, interactive or not.
export function escapeDoubleQuoted(arg: string): string {
	return arg.replace(/([\\"$`])/g, "\\$1").replace(/!/g, `"'!'"`);
}

// shellQuote returns s as a single shell word: as is when it holds only
// characters no shell (sh, bash, zsh) treats specially, single-quoted
// otherwise, so a key name with a space or a "$(...)" stays one argument.
export function shellQuote(s: string): string {
	if (/^[\w@%+:,./-]+$/.test(s)) return s;
	return `'${s.replace(/'/g, "'\\''")}'`;
}

// argSlotText is the text of a $help command's arg slot. A qeval slot
// carries its param type and gets a Gno literal for it, inside the
// double-quoted -data "pkg.F(...)"; a maketx call slot has none and keeps
// the raw value, which gnokey parses itself, inside $'...'. Each is
// escaped for the quotes it sits in.
export function argSlotText(value: string, type: string): string {
	if (!value) return "";
	return type
		? escapeDoubleQuoted(gnoLiteral(value, type))
		: escapeShellSpecialChars(value);
}

// addressSlotText is the key or address slot of $help's and $run's commands,
// quoted: a key name may hold a space or a quote.
export function addressSlotText(address: string): string {
	const key = address.trim();
	return key ? shellQuote(key) : "ADDRESS";
}

export function toKebabCase(str: string): string {
	return str
		.replace(/([a-z])([A-Z])/g, "$1-$2") // replace camelCase with dash-separated words
		.toLowerCase(); // convert to lowercase
}

export function toCamelCase(str: string): string {
	str = str.replace(/-([a-z])/g, (_, letter) => letter.toUpperCase());
	return str.charAt(0).toLowerCase() + str.slice(1);
}

export function findFirstInclusive(
	root: HTMLElement,
	selector: string,
): HTMLElement | null {
	return root.matches(selector) ? root : root.querySelector(selector);
}

export function findAllInclusive(
	root: HTMLElement,
	selector: string,
): HTMLElement[] {
	const result: HTMLElement[] = [];
	if (root.matches(selector)) result.push(root);
	result.push(
		...(Array.from(root.querySelectorAll(selector)) as HTMLElement[]),
	);
	return result;
}

// EvalResult is one /_/api/eval answer. isError marks the chain's answer to
// the expression (it failed); unavailable marks a request gnoweb or the node
// could not answer (rate limit, outage, network, abort), which says nothing
// about the expression and is shown without the "Error:" prefix.
export interface EvalResult {
	text: string;
	// html is the result as the state explorer's tree, when asked for and
	// gnoweb could show it so.
	html?: string;
	isError: boolean;
	unavailable: boolean;
}

// postJSON posts body as JSON, the form gnoweb's /_/api endpoints take: a
// cross-site request needs a preflight they never approve.
function postJSON(
	url: string,
	body: object,
	signal?: AbortSignal,
): Promise<Response> {
	return fetch(url, {
		method: "POST",
		headers: { "Content-Type": "application/json" },
		body: JSON.stringify(body),
		signal,
	});
}

// postEval evaluates expression in pkgPath through gnoweb's /_/api/eval,
// asking for the result as a tree with format "tree". signal aborts a
// request a newer one supersedes.
export async function postEval(
	pkgPath: string,
	expression: string,
	signal?: AbortSignal,
	format?: "tree",
): Promise<EvalResult> {
	try {
		const response = await postJSON(
			"/_/api/eval",
			{ pkg_path: pkgPath, expression, format },
			signal,
		);
		const json = await response.json().catch(() => ({}));
		const { status } = response;
		if (status === 429 || status >= 500) {
			const text = json.error || `HTTP ${status}`;
			return { text, isError: false, unavailable: true };
		}
		if (json.error) {
			const text = `Error: ${json.error}`;
			return { text, isError: true, unavailable: false };
		}
		if (!response.ok) {
			const text = `Error: HTTP ${status}`;
			return { text, isError: true, unavailable: false };
		}
		if (typeof json.html === "string") {
			return { text: "", html: json.html, isError: false, unavailable: false };
		}
		const text = json.result ?? "";
		return { text, isError: false, unavailable: false };
	} catch {
		const text = "gnoweb could not be reached, try again shortly";
		return { text, isError: false, unavailable: true };
	}
}

// A bech32 account address. Same shape as omnisearch addressPattern, whose
// prefix is `g` on every shipped binary and which the rest of gnoweb assumes
// too.
export const ADDRESS_PATTERN = /^g1[02-9ac-hj-np-z]{38}$/;

// isAddress checks a bech32 address's checksum (BIP-173), as the server
// does: the shape alone lets a typo through.
export function isAddress(s: string): boolean {
	if (!ADDRESS_PATTERN.test(s)) return false;
	const charset = "qpzry9x8gf2tvdw0s3jn54khce6mua7l";
	const sep = s.lastIndexOf("1");
	const hrp = [...s.slice(0, sep)].map((c) => c.charCodeAt(0));
	const values = [
		...hrp.map((c) => c >> 5),
		0,
		...hrp.map((c) => c & 31),
		...[...s.slice(sep + 1)].map((c) => charset.indexOf(c)),
	];
	const gen = [0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3];
	let chk = 1;
	for (const v of values) {
		const top = chk >>> 25;
		chk = ((chk & 0x1ffffff) << 5) ^ v;
		for (let i = 0; i < 5; i++) if (((top >>> i) & 1) !== 0) chk ^= gen[i];
	}
	return chk === 1;
}

// TxResult is a transaction as /_/api/tx-result reports it.
export interface TxResult {
	hash: string;
	height: number;
	success: boolean;
	gas_used: number;
	fee: string;
	error?: string;
}

// postTxResult asks gnoweb's /_/api/tx-result for the node's height, a
// transaction, or why the request is wrong. Null when it could not answer (a
// rate limit, a busy or unreachable indexer): a watch asks again.
export async function postTxResult(
	body: Record<string, string | number>,
	signal?: AbortSignal,
): Promise<{ height?: number; tx?: TxResult; error?: string } | null> {
	try {
		const response = await postJSON("/_/api/tx-result", body, signal);
		const { status } = response;
		if (status === 429 || status >= 500) return null;
		return await response.json();
	} catch {
		return null;
	}
}

// gnoStringLiteral matches exactly one Gno string literal: interpreted,
// with only the escapes Go's spec allows, or raw.
const gnoStringLiteral =
	/^(?:"(?:[^"\\\n]|\\(?:[abfnrtv\\"]|[0-7]{3}|x[0-9A-Fa-f]{2}|u[0-9A-Fa-f]{4}|U[0-9A-Fa-f]{8}))*"|`[^`]*`)$/;

// gnoOperand matches one operand that is no expression: a signed number,
// a rune literal, or a name such as true, nil or a constant.
const gnoOperand =
	/^(?:[+-]?\.?[0-9][0-9A-Za-z_.]*(?:[eEpP][+-][0-9_]+)?|'(?:[^'\\\n]|\\[^\n][0-9A-Fa-f]{0,7})'|[A-Za-z_][A-Za-z0-9_]*)$/;

// gnoLiteral turns a typed value into one Gno operand for its param type,
// never an expression: a link's prefilled value must not make a card
// evaluate (and show as its function's result) anything but that function.
// A string or an address is kept only when it is exactly one string
// literal; any other type also keeps a number, a rune or a name. Anything
// else is quoted, so it reaches the function as a string.
export function gnoLiteral(value: string, type: string): string {
	const asIs =
		gnoStringLiteral.test(value) ||
		(type !== "string" && type !== "address" && gnoOperand.test(value));
	return asIs ? value : JSON.stringify(value);
}

// zeroLiteral is a Gno literal of the zero value for a parameter type, as
// the package's doc renders it: "" for strings and addresses, 0 for
// numbers, false for bool and nil for the rest, a placeholder the reader
// replaces.
export function zeroLiteral(type: string): string {
	if (type === "string" || type === "address") return '""';
	if (type === "bool") return "false";
	if (/^(u?int(8|16|32|64)?|uintptr|byte|rune|float(32|64))$/.test(type))
		return "0";
	return "nil";
}

// paramValue is a param's value as the evals and the printed commands carry
// it: trimmed, unless $help types it string. A form's fields have no type.
export function paramValue(value: string, type: string): string {
	return type === "string" ? value : value.trim();
}

// evalArgs turns a function card's param inputs, in order, into Gno
// arguments: each paramValue as a literal for the input's param type, each
// empty one as its zero value. The template renders one input per param,
// and every one counts, so unnamed or repeated names ("_") keep their
// argument. full is false while any param is empty.
export function evalArgs(
	inputs: Pick<HTMLInputElement, "value" | "getAttribute">[],
): { args: string[]; full: boolean } {
	let full = true;
	const args = inputs.map((input) => {
		const type = input.getAttribute("data-action-function-type-value") ?? "";
		const value = paramValue(input.value, type);
		if (!value) full = false;
		return value ? gnoLiteral(value, type) : zeroLiteral(type);
	});
	return { args, full };
}

// downloadBlob saves blob as filename through a temporary object URL.
export function downloadBlob(blob: Blob, filename: string): void {
	const url = URL.createObjectURL(blob);
	const a = document.createElement("a");
	a.href = url;
	a.download = filename;
	a.click();
	URL.revokeObjectURL(url);
}

export function makeIcon(icon: string): SVGSVGElement {
	const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
	svg.classList.add("c-icon");
	const use = document.createElementNS("http://www.w3.org/2000/svg", "use");
	use.setAttribute("href", `#ico-${icon}`);
	svg.appendChild(use);
	return svg;
}

export function makeCopyIcon(): SVGSVGElement {
	const svg = makeIcon("copy");
	svg.querySelector("use")?.setAttribute("data-copy-target", "icon");

	const checkUse = document.createElementNS(
		"http://www.w3.org/2000/svg",
		"use",
	);
	checkUse.setAttribute("href", "#ico-check");
	checkUse.setAttribute("data-copy-target", "icon");
	checkUse.classList.add("u-hidden", "u-color-valid");
	svg.appendChild(checkUse);
	return svg;
}

// copyTree copies a selection that covers rows of a state tree under root
// with each row on one line, read while .is-copying lays the rows out as
// text.
export function copyTree(e: ClipboardEvent, root: HTMLElement): void {
	const sel = document.getSelection();
	if (!e.clipboardData || !sel || sel.isCollapsed) return;
	const range = sel.getRangeAt(0);
	const rows = root.querySelectorAll(".row[data-shape]");
	if (!Array.from(rows).some((r) => range.intersectsNode(r))) return;
	root.classList.add("is-copying");
	const text = sel.toString();
	root.classList.remove("is-copying");
	e.clipboardData.setData("text/plain", text);
	e.preventDefault();
}

// setPrefCookie writes a SameSite=Lax preference cookie, adding Secure
// on HTTPS. Used by controllers that mirror a JS preference to a cookie
// so the server can stamp the right state on first paint.
export function setPrefCookie(
	name: string,
	value: string,
	maxAge: number,
): void {
	const secure = location.protocol === "https:" ? ";Secure" : "";
	document.cookie = `${name}=${value};path=/;max-age=${maxAge};SameSite=Lax${secure}`;
}

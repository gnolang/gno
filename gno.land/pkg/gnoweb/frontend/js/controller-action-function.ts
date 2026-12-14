import {
	addressSlotText,
	argSlotText,
	BaseController,
	debounce,
	evalArgs,
	isAddress,
	paramValue,
	postEval,
	postTxResult,
	type TxResult,
} from "./controller.js";
import type { ActionMode } from "./controller-action-header.js";

// A watch asks every 5 seconds for two minutes, then every 30 seconds up
// to ten: Full Security's steps can take a while to send.
const TX_POLL_MS = 5000;
const TX_SLOW_POLL_MS = 30_000;
const TX_FAST_MS = 120_000;
const TX_WATCH_MS = 600_000;
// A start height that does not come in this long counts as unreadable.
const TX_START_MS = 10_000;
// A transaction hash as gnokey prints it, after "TX HASH:".
const TX_HASH = /^[A-Za-z0-9+/]{43}=$/;
type TxState =
	| "ask"
	| "waiting"
	| "lost"
	| "unreachable"
	| "success"
	| "failure";
// The states with no result yet, which a new address can still follow.
const TX_OPEN: TxState[] = ["ask", "waiting", "lost", "unreachable"];

type TxWatch = { caller: string; after: number } | { hash: string };

export class ActionFunctionController extends BaseController {
	protected sendValue: string | null = null;
	declare _funcName: string | null;
	declare _pkgPath: string | null;
	declare _paramInputsCache: HTMLInputElement[];
	declare _params: Record<string, string>;
	// The live result's last request, aborted when a newer one starts.
	declare _qevalAbort?: AbortController;
	// The Key / Address field's value, whose g1 address a watch follows.
	declare _address?: string;
	// The chain's height when the reader last copied the command or clicked
	// Execute, and the last result shown: their transaction lands above both.
	declare _txStart?: Promise<number | undefined>;
	declare _txShown?: number;
	// The state shown, the last watch, which Keep watching runs again, and the
	// abort of what is running.
	declare _txState?: TxState;
	declare _txWatch?: TxWatch;
	declare _txAbort?: AbortController;

	// Cached params inputs
	private get _paramInputs(): HTMLInputElement[] {
		if (!this._paramInputsCache) {
			this._paramInputsCache = this.getTargets(
				"param-input",
			) as HTMLInputElement[];
		}
		return this._paramInputsCache;
	}

	protected connect(): void {
		this.initializeDOM({
			"send-code": this.getTargets("send-code"),
		});

		this._funcName = this.getValue("name") || null;
		this._pkgPath = this.getValue("pkgpath") || null;

		this._initializeArgs();
		this._listenForEvents();

		// Served hidden: Eval only works from here on.
		const evalButton = this.getTarget("eval-button");
		if (evalButton) evalButton.hidden = false;

		// A copy of the command or an Execute is a transaction on its way.
		if (this.getTarget("tx-result")) {
			for (const el of this.getTargets("watch")) {
				el.addEventListener("click", () => this._onSend());
			}
		}

		// Some functions may have no params, or all params already have values
		this._updateQEvalResult();

		// Dispatch initial params state for wallet integration
		this._dispatchParamsChanged();
	}

	// listen for events from action-header controller
	private _listenForEvents(): void {
		// Listen for mode changes from action-header controller
		this.on("mode:changed", (event: Event) => {
			const customEvent = event as CustomEvent;
			const mode: ActionMode = customEvent.detail.mode;
			this._updateAllFunctionsMode(mode);
		});

		// Listen for address changes from action-header controller
		this.on("address:changed", (event: Event) => {
			const customEvent = event as CustomEvent;
			const address = customEvent.detail.address;
			this._updateAllFunctionsAddress(address);
			this._address = address.trim();
			// A new address while the card has no result: follow its call from
			// the same start. A hash the reader chose stays followed.
			const watch = this._txWatch;
			if (
				isAddress(this._address) &&
				!!this._txState &&
				TX_OPEN.includes(this._txState) &&
				!(watch && ("hash" in watch || watch.caller === this._address))
			) {
				this._watchCall();
			}
		});
	}

	// update all functions mode
	private _updateAllFunctionsMode(mode: ActionMode): void {
		// Update mode-specific elements within each function scope
		const modeElements = this.getTargets("mode");

		modeElements.forEach((modeElement) => {
			const isVisible = this.getValue("mode", modeElement) === mode;
			modeElement.classList.toggle("u-inline", isVisible);
			modeElement.classList.toggle("u-hidden", !isVisible);
			modeElement.dataset.copyTarget =
				isVisible && this._funcName ? `action-function-${this._funcName}` : "";
		});
	}

	// update all functions address
	private _updateAllFunctionsAddress(address: string): void {
		// Update address elements
		const addressElements = this.getTargets("address");
		addressElements.forEach((addressElement) => {
			addressElement.textContent = addressSlotText(address);
		});
	}

	// get current value for a param name (handles checkbox multiple values)
	private _getParamCurrentValue(paramName: string): string {
		return this._inputsValue(
			this._paramInputs.filter(
				(inp) => this.getValue("param", inp) === paramName,
			),
		);
	}

	// the value of one param's inputs: several for a radio or a checkbox
	private _inputsValue(inputs: HTMLInputElement[]): string {
		if (!inputs.length) return "";

		const firstInput = inputs[0];

		// Checkbox: join all checked values
		if (firstInput.type === "checkbox") {
			return inputs
				.filter((inp) => inp.checked)
				.map((inp) => inp.value.trim())
				.join(",");
		}

		// Radio: find checked one
		if (firstInput.type === "radio") {
			const checked = inputs.find((inp) => inp.checked);

			return checked?.value.trim() || "";
		}

		// Other: the value the live result and Eval evaluate too (evalArgs).
		return paramValue(firstInput.value, this.getValue("type", firstInput));
	}

	// initialize the args
	private _initializeArgs(): void {
		// multiple values (radio or checkbox) to be initialized only once
		const processed = new Set<string>();

		// Build params tree and initialize the args
		this._params = {};
		this._paramInputs.forEach((input) => {
			const paramName = this.getValue("param", input) || "";

			if (!paramName || processed.has(paramName)) return;

			const value = this._getParamCurrentValue(paramName);
			this._params[paramName] = value;
			if (value) this._updateArgInURLs(paramName, value);

			processed.add(paramName);
		});
		this._fillArgSlots();
	}

	// debounced update all args and update the qeval result
	private _debouncedUpdateAllArgs = debounce((paramName: string) => {
		this._fillArgSlots();
		this._debouncedQEval();
		if (!paramName) return;
		this._updateArgInURLs(paramName, this._getParamCurrentValue(paramName));
		this._dispatchParamsChanged();
	}, 50);

	// The live result queries the rate-limited /_/api/eval: wait for a pause
	// in typing instead of sending one request per keystroke.
	private _debouncedQEval = debounce(() => this._updateQEvalResult(), 400);

	// Dispatch params:changed event uppon parameter updates.
	private _dispatchParamsChanged(): void {
		if (!this._funcName || !this._pkgPath) return;

		this.dispatch("params:changed", {
			pkgPath: this._pkgPath,
			funcName: this._funcName,
			params: { ...this._params },
			send: this.sendValue || undefined,
		});
	}

	// Fills the printed commands' arg slots. A slot and its param's inputs
	// share a key: the param's position on $help, where names repeat or are
	// missing ("_"); its name in a form, whose inputs carry no position.
	private _fillArgSlots(): void {
		const inputs = new Map<string, HTMLInputElement[]>();
		for (const input of this._paramInputs) {
			const key = this.getValue("arg", input) || this.getValue("param", input);
			const group = inputs.get(key);
			if (group) group.push(input);
			else inputs.set(key, [input]);
		}
		this.getTargets("arg").forEach((slot) => {
			slot.textContent = argSlotText(
				this._inputsValue(inputs.get(this.getValue("arg", slot)) ?? []),
				this.getValue("type", slot),
			);
		});
	}

	// Update function execute (form) and anchor (copy button) with new parameter
	private _updateArgInURLs(paramName: string, value: string): void {
		const executeForm = this.getTarget("function-execute") as HTMLFormElement;
		const anchorButton = this.getTarget("function-anchor") as HTMLButtonElement;
		if (!executeForm && !anchorButton) return;

		const baseUrl =
			executeForm?.getAttribute("action") ||
			anchorButton?.getAttribute("data-copy-text-value");
		if (!baseUrl) return;

		const parts = baseUrl.split("&");
		const encodedValue = encodeURIComponent(value);
		const index = parts.findIndex(
			(part, i) => i > 0 && part.startsWith(`${paramName}=`),
		);
		if (index !== -1) {
			parts[index] = `${paramName}=${encodedValue}`;
		} else {
			parts.push(`${paramName}=${encodedValue}`);
		}

		const updatedUrl = parts.join("&");

		executeForm?.setAttribute("action", updatedUrl);
		anchorButton?.setAttribute("data-copy-text-value", updatedUrl);
	}

	// Update the qeval result
	// If there is no "qeval-result" target, then do nothing.
	// Placeholder texts and the error class are all read from data-* attributes
	// on the target so the contract is shared with analytics.ts.
	private async _updateQEvalResult(): Promise<void> {
		// Any newer update, even one that only shows the placeholder, voids
		// the request still in flight: abort it, and drop its answer should
		// it land anyway.
		this._qevalAbort?.abort();
		const resultTarget = this.getTarget("qeval-result") as HTMLElement;

		// Crossing functions have no qeval-result target.
		if (!resultTarget) return;

		const placeholder = resultTarget.dataset.qevalPlaceholder ?? "";
		const unavailable = resultTarget.dataset.qevalUnavailable ?? "";
		const errorClass = resultTarget.dataset.qevalErrorClass ?? "u-color-danger";

		// Until every param has a value, show the placeholder.
		const { args, full } = evalArgs(this._paramInputs);
		if (!full) {
			resultTarget.textContent = placeholder;
			resultTarget.classList.remove(errorClass);
			return;
		}

		// The same expression as the Eval button's: one Gno literal per param.
		const expression = `${this._funcName}(${args.join(", ")})`;

		const abort = new AbortController();
		this._qevalAbort = abort;
		const res = await postEval(this._pkgPath ?? "", expression, abort.signal);
		if (abort.signal.aborted) return;
		// A rate limit or an outage says nothing about the function: show the
		// neutral text analytics ignores, not an error.
		resultTarget.textContent = res.unavailable ? unavailable : res.text;
		resultTarget.classList.toggle(errorClass, res.isError);
	}

	// TRANSACTION WATCH (see ui/tx_result)

	// A copy or an Execute: a new transaction, above the height read now.
	private _onSend(): void {
		this._txStart = postTxResult({}, AbortSignal.timeout(TX_START_MS)).then(
			(res) => res?.height,
		);
		this._watchCall();
	}

	// Follows the reader's call to this function sent since their last copy
	// or Execute, or asks for the address that names it.
	private async _watchCall(): Promise<void> {
		this._txAbort?.abort();
		this._txWatch = undefined;
		const caller = this._address ?? "";
		if (!isAddress(caller)) return this._showTx("ask");
		// Stop, a hash or a newer copy while the height is read abort it.
		const abort = new AbortController();
		this._txAbort = abort;
		this._showWatching(caller);
		// Read late, the height can only make the watch miss the call, never
		// show an earlier one.
		const height =
			(await this._txStart) ??
			(await postTxResult({}, AbortSignal.timeout(TX_START_MS)))?.height;
		if (abort.signal.aborted) return;
		if (height === undefined) return this._showTx("unreachable");
		// Every retry starts from the first height that came in.
		this._txStart = Promise.resolve(height);
		this._watch({ caller, after: Math.max(height, this._txShown ?? 0) });
	}

	// Asks until the transaction is in the indexer, then shows it.
	private async _watch(watch: TxWatch): Promise<void> {
		this._txAbort?.abort();
		const abort = new AbortController();
		this._txAbort = abort;
		this._txWatch = watch;
		const query = {
			...watch,
			path: this._pkgPath ?? "",
			func: this._funcName ?? "",
		};
		this._showWatching("hash" in watch ? watch.hash : watch.caller);

		// Whether any request was answered: a watch nobody answered says so,
		// rather than that nothing was sent.
		let answered = false;
		const begin = Date.now();
		while (Date.now() - begin < TX_WATCH_MS) {
			const res = await postTxResult(query, abort.signal);
			if (abort.signal.aborted) return;
			if (res?.tx) return this._showTxResult(res.tx);
			if (res?.error) return this._askAgain(res.error);
			answered ||= res !== null;
			const fast = Date.now() - begin < TX_FAST_MS;
			// Two minutes with no answer at all: say so, rather than wait ten.
			if (!fast && !answered) break;
			await new Promise((r) =>
				setTimeout(r, fast ? TX_POLL_MS : TX_SLOW_POLL_MS),
			);
			if (abort.signal.aborted) return;
		}
		this._showTx(answered ? "lost" : "unreachable");
	}

	private _showTxResult(tx: TxResult): void {
		this._txShown = Math.max(tx.height, this._txShown ?? 0);
		this._fillTx("tx-height", String(tx.height));
		this._fillTx("tx-gas", tx.gas_used.toLocaleString("en-US"));
		this._fillTx("tx-fee", tx.fee);
		this._fillTx("tx-error", tx.error ?? "");
		this._fillTx("tx-link", tx.hash);
		for (const link of this.getTargets("tx-link") as HTMLAnchorElement[]) {
			link.href = `/$search?q=${encodeURIComponent(`tx:${tx.hash}`)}`;
		}
		this._showTx(tx.success ? "success" : "failure");
	}

	// Shows the waiting state for an address or a hash: its ends tell it
	// apart, and the whole is in the title.
	private _showWatching(id: string): void {
		this._fillTx("tx-watched", `${id.slice(0, 10)}…${id.slice(-6)}`);
		for (const el of this.getTargets("tx-watched")) el.title = id;
		this._showTx("waiting");
	}

	private _fillTx(target: string, text: string): void {
		for (const el of this.getTargets(target)) el.textContent = text;
	}

	// Shows the elements of one state, or hides the block for none, and
	// says it to assistive tech.
	private _showTx(state: TxState | null): void {
		const block = this.getTarget("tx-result");
		if (!block) return;
		const hadFocus = block.contains(document.activeElement);
		this._txState = state ?? undefined;
		block.hidden = state === null;
		for (const el of this.getTargets("tx-state")) {
			el.hidden = !this.getValue("state", el)
				.split(" ")
				.includes(state ?? "");
		}
		// The status line says the shown lines: a state's words, an outcome's
		// title and reason.
		const status = this.getTarget("tx-status");
		if (status) {
			const lines = block.querySelectorAll(
				":is(p, h4):not([hidden], [hidden] *)",
			);
			status.textContent = [...lines]
				.map((el) => (el.querySelector("span") ?? el).textContent)
				.join(" ");
		}
		// The control the reader was on may have just been hidden: move the
		// focus to the new state's own (each has one), never to the page.
		if (!hadFocus) return;
		const next =
			state === null
				? this.getTargets("watch").at(-1)
				: block.querySelector<HTMLElement>(
						":is(button, input, a):not([hidden] *)",
					);
		next?.focus();
	}

	// Shows why the server refused the watch, on the field that can fix it,
	// and says it; the field takes the focus only if the reader is in the
	// block, never from elsewhere on the page.
	private _askAgain(reason: string): void {
		const hadFocus = this.getTarget("tx-result")?.contains(
			document.activeElement,
		);
		// The refused watch is over: a new address starts the next one.
		this._txWatch = undefined;
		this._showTx("ask");
		const input = this.getTarget("tx-input") as HTMLInputElement;
		input.setCustomValidity(reason);
		if (hadFocus) input.reportValidity();
		const status = this.getTarget("tx-status");
		if (status) status.textContent = reason;
	}

	// DOM ACTIONS

	// Takes the address or the hash the card asked for (DOM action). An
	// address goes to the Key / Address field, so the commands and the next
	// visit use it too, and the watch starts from its address:changed.
	public follow(event: Event): void {
		event.preventDefault();
		const input = this.getTarget("tx-input") as HTMLInputElement;
		const value = input.value.trim().replace(/^TX HASH:\s*/i, "");
		input.setCustomValidity("");
		if (isAddress(value)) {
			// The card's own choice replaces a hash it followed.
			this._txWatch = undefined;
			this.dispatch("address:set", { address: value });
		} else if (TX_HASH.test(value)) {
			this._watch({ hash: value });
		} else {
			input.setCustomValidity(
				"Enter a g1 address, or the TX HASH gnokey printed.",
			);
			input.reportValidity();
		}
	}

	// Runs the last watch again (DOM action): a hash as it was, a call for the
	// address in Key / Address now.
	public watchAgain(): void {
		const watch = this._txWatch;
		if (watch && "hash" in watch) this._watch(watch);
		else this._watchCall();
	}

	// Ends the watch and hides its block (DOM action).
	public stopWatch(): void {
		this._txAbort?.abort();
		this._showTx(null);
	}

	// Dispatch eval:expression event (DOM action), built from the params
	// typed in the card. With every param filled (or none), the evaluator
	// runs it; otherwise it selects the arguments for the reader to finish.
	public triggerEval(): void {
		const { args, full } = evalArgs(this._paramInputs);
		this.dispatch("eval:expression", {
			expression: `${this._funcName || ""}(${args.join(", ")})`,
			autoEval: full,
		});
	}

	// update all args (DOM action)
	public updateAllArgs(event: Event): void {
		const target = event.target as HTMLInputElement;
		const paramName = this.getValue("param", target);

		// get the current value for the param name and update params tree
		if (paramName) {
			this._params[paramName] = this._getParamCurrentValue(paramName);
		}
		this._debouncedUpdateAllArgs(paramName);
	}

	// update all functions send (DOM action)
	public updateAllFunctionsSend(
		event: Event & { params?: Record<string, unknown> },
	): void {
		const send = (event.params?.send as boolean) || false;
		this.sendValue = send ? this.getValue("send") : null;
		this.getDOMArray("send-code").forEach((sendElement) => {
			sendElement.textContent = this.sendValue || "";
		});
		this._dispatchParamsChanged();
	}
}

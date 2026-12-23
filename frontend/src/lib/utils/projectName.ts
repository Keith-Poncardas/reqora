const WHITESPACE_RE = /\s/;
const LETTER_RE = /\p{L}/u;
const NUMBER_RE = /\p{N}/u;

/**
 * Formats a project name into strict every-word Title Case across whitespace
 * and hyphen boundaries while preserving surrounding and internal spacing for
 * smooth real-time typing (for example, `"InVentory sYsTEM"` ->
 * `"Inventory System"`, `"direct-selling"` -> `"Direct-Selling"`,
 * `"client's portal"` -> `"Client's Portal"`).
 *
 * Mirrors Go `projects.TitleCaseProjectName` in `backend/internal/projects/models.go`.
 *
 * @param raw - Raw project name text from user input.
 * @returns Title-cased text preserving original spacing and punctuation.
 */
export function formatProjectNameInput(raw: string): string {
	if (raw.length === 0) {
		return '';
	}
	let out = '';
	let atWordStart = true;
	for (const ch of raw) {
		if (WHITESPACE_RE.test(ch) || ch === '-') {
			out += ch;
			atWordStart = true;
		} else if (LETTER_RE.test(ch)) {
			if (atWordStart) {
				out += ch.toUpperCase();
				atWordStart = false;
			} else {
				out += ch.toLowerCase();
			}
		} else if (NUMBER_RE.test(ch)) {
			out += ch;
			atWordStart = false;
		} else {
			out += ch;
		}
	}
	return out;
}

/**
 * Trims surrounding whitespace and applies strict every-word Title Case
 * formatting to match server-side `projects.NormalizeProjectName`.
 *
 * @param raw - Raw project name string prior to API submission.
 * @returns Trimmed, Title-Case normalized project name.
 */
export function normalizeProjectName(raw: string): string {
	return formatProjectNameInput(raw.trim());
}

/**
 * Applies real-time Title Case formatting directly to an `<input>` element
 * while preserving the user's current caret and selection offsets.
 *
 * @param input - Active HTMLInputElement emitting an `input` event.
 * @returns The formatted string value written to the input element.
 */
export function applyTitleCaseToInput(input: HTMLInputElement): string {
	const start = input.selectionStart;
	const end = input.selectionEnd;
	const formatted = formatProjectNameInput(input.value);
	if (input.value !== formatted) {
		input.value = formatted;
		if (start !== null && end !== null) {
			const clampedStart = Math.min(start, formatted.length);
			const clampedEnd = Math.min(end, formatted.length);
			input.setSelectionRange(clampedStart, clampedEnd);
		}
	}
	return formatted;
}

/**
 * Computes responsive bold typography utility classes for Home (`/`) Workspace
 * project card titles so project names stay bold and readable across multiple
 * lines instead of truncating on a single line.
 *
 * Length tiers:
 * - `<= 28` chars: `text-base` (16px) bold, natural wrapping
 * - `29..55` chars: `text-sm` (14px) bold, multi-line wrapping with no truncation
 * - `> 55` chars: `text-[13px]` (13px) bold, clamped only past 3 lines (`line-clamp-3`)
 *
 * @param name - Project display name.
 * @returns Tailwind utility class string for `<CardTitle>`.
 */
export function workspaceCardTitleClass(name: string): string {
	const len = name.trim().length;
	if (len <= 28) {
		return 'min-w-0 break-words text-base font-bold leading-snug';
	}
	if (len <= 55) {
		return 'min-w-0 break-words text-sm font-bold leading-snug';
	}
	return 'min-w-0 break-words text-[13px] font-bold leading-snug line-clamp-3';
}

// Puts a word wider than any phone into every text of an API answer, so
// `?mock=long` shows each screen with the worst text agents and users write.
// Everything not listed here as a machine value is text: a new field is covered
// without touching this file.

export const LONG_WORD = 'Averylongunbreakable_identifier_or_file_name_that_is_wider_than_any_phone_screen_ever_is';

/** Fields the app compares, looks up or computes with, kept as they are with everything in them. */
const MACHINE = new Set([
  ...['id', 'artifactId', 'artifacts', 'image', 'optionIds', 'showIf', 'sessionId', 'hash', 'data'],
  ...['type', 'kind', 'status', 'statuses', 'stage', 'loopStage', 'purpose', 'action', 'origin', 'origins', 'source', 'import', 'transport', 'signIn'],
  ...['agent', 'model', 'models', 'imageModels', 'piModels', 'chatgptModels', 'cursorModels', 'effort', 'efforts', 'platforms'],
  ...['state', 'ci', 'mergeableState', 'conclusion', 'verdict', 'cron', 'mime', 'vapidPublicKey'],
]);

const MACHINE_VALUE = /^(\d{4}-\d\d-\d\dT|https?:|data:)/;

/** `files` holds file names (a skill's) or artifact ids (a round's, a proof's), which have no extension. */
const isArtifactId = (key: string, v: string) => key === 'files' && !v.includes('.');

/** Puts the long word behind the line's first word, so markdown keeps its shape and a cut-off end still shows it. */
function lengthenLine(line: string, i: number, lines: string[]): string {
  const tableHead = /^\|[\s:|-]+$/.test(lines[i + 1] ?? '');
  if (!/[\p{L}\p{N}]/u.test(line) || tableHead || line.startsWith('```')) return line;
  const at = /\p{L}{2,}(?= )/u.exec(line);
  const end = at ? at.index + at[0].length : line.length;
  return `${line.slice(0, end)} ${LONG_WORD}${line.slice(end)}`;
}

/** The value with the long word in every line of every text in it. */
export function lengthen<T>(value: T, key = ''): T {
  const walk = (v: unknown, k: string): unknown => {
    if (MACHINE.has(k)) return v;
    if (typeof v === 'string') return MACHINE_VALUE.test(v) || isArtifactId(k, v) ? v : v.split('\n').map(lengthenLine).join('\n');
    if (Array.isArray(v)) return v.map((x) => walk(x, k));
    if (v && typeof v === 'object') return Object.fromEntries(Object.entries(v).map(([name, x]) => [name, walk(x, name)]));
    return v;
  };
  return walk(value, key) as T;
}

/** Undoes lengthen in what the app sends back (a path, a JSON body), so the mock finds what it names. */
export const shorten = (text: string): string => text.replaceAll(` ${LONG_WORD}`, '').replaceAll(encodeURIComponent(` ${LONG_WORD}`), '');

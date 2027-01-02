// Dictation: turns speech into text at the cursor of a text box with the
// browser's built-in speech recognition (Web Speech API). No audio goes to the
// Sprintmind server; the browser's maker may get it (docs/adr/0027).

import { clean } from './speech';

/** The parts of the browser's `SpeechRecognition` that dictation uses. */
export interface Recognizer {
  lang: string;
  continuous: boolean;
  interimResults: boolean;
  onresult: ((e: { results: Results }) => void) | null;
  onerror: ((e: { error: string }) => void) | null;
  onend: (() => void) | null;
  start(): void;
  /** Ends listening; a last result may still follow. */
  stop(): void;
  /** Ends listening without another result. */
  abort(): void;
}

/** What was heard since the recognizer started: a list of phrases, the last ones still being corrected. */
export type Results = ArrayLike<{ isFinal: boolean; 0: { transcript: string; confidence: number } }>;

/** A text box that can be dictated into. */
export interface TextBox {
  text(): string;
  /** The end of the selection, or the end of the text when the user never placed a cursor. */
  caret(): number;
  /** Replaces a part of the text, as if typed. `moved` says where a cursor goes; without it the cursor is put after the new text. */
  write(from: number, to: number, insert: string, moved?: (caret: number) => number): void;
  /** Reports every edit the user makes; returns how to stop that. */
  watch(onedit: () => void): () => void;
}

/** Listening ends after this long without a word. */
const SILENCE_MS = 60_000;
/** How long the last correction may take after a tap on stop. */
const LAST_WORDS_MS = 3_000;
/** A recognizer that ends this soon without hearing anything did not really listen. */
const QUICK_MS = 1_000;
const RETRY_MS = 300;
const MAX_QUICK_ENDS = 3;

/** The language to listen for: the device's first English region, else US English. */
export function englishOf(languages: readonly string[]): string {
  return languages.find((l) => /^en-[a-z]{2}$/i.test(l)) ?? 'en-US';
}

interface Device {
  userAgent: string;
  platform: string;
  maxTouchPoints: number;
}

/** Every browser of an iPhone or iPad; an iPad may pose as a Mac, which has no touch screen. */
export function isAppleMobile(d: Device): boolean {
  return /iPhone|iPad|iPod/.test(d.userAgent) || (/^Mac/.test(d.platform) && d.maxTouchPoints > 1);
}

/** One phrase as Android hears it. Some versions list each guess as a phrase of its own, so a better guess replaces the one before it. */
export function androidPhrase(results: Results): string {
  const parts: string[] = [];
  let guess = false;
  for (const r of Array.from(results)) {
    const text = clean(r[0].transcript);
    if (!text) continue;
    if (guess || (parts.length && text.toLowerCase().startsWith(parts[parts.length - 1].toLowerCase()))) parts.pop();
    parts.push(text);
    guess = !r.isFinal || r[0].confidence === 0;
  }
  return parts.join(' ');
}

export interface Edit {
  from: number;
  to: number;
  /** How many characters replaced `from` to `to`. */
  inserted: number;
}

/** What changed between two texts; the cursor after the edit tells apart places that look the same. */
export function editBetween(before: string, after: string, caret: number): Edit {
  let same = after.length - caret;
  if (same > before.length || !before.endsWith(after.slice(caret))) same = 0;
  let from = 0;
  let max = Math.min(before.length, after.length) - same;
  while (from < max && before[from] === after[from]) from++;
  max -= from;
  while (max > 0 && before[before.length - 1 - same] === after[after.length - 1 - same]) {
    same++;
    max--;
  }
  return { from, to: before.length - same, inserted: after.length - same - from };
}

/** Where a cursor goes when `from` to `to` becomes `length` characters: one at the end stays at the end. */
function moveCaret(caret: number, from: number, to: number, length: number): number {
  if (caret >= to) return caret + length - (to - from);
  return Math.min(caret, from + length);
}

/** What a word follows without a space: a space, or an opening bracket or quote. */
const OPENING = /(?:[\s([{“‘/]|(?:^|[\s([{])["'])$/;
/** What follows a word without a space: a space, punctuation, or a closing bracket or quote. */
const CLOSING = /^(?:[\s.,;:!?)\]}”’…/]|["'](?:$|[\s.,;:!?)\]}]))/;

/** The phrase with the spaces it needs between `before` and `after`. */
export function spaced(phrase: string, before: string, after: string): string {
  if (!phrase) return '';
  const lead = before && !OPENING.test(before) && !CLOSING.test(phrase) ? ' ' : '';
  const trail = after && !CLOSING.test(after) ? ' ' : '';
  return lead + phrase + trail;
}

/** Writes phrases into a box, replacing only the phrase that is still being corrected. */
class Writer {
  #from: number;
  #to: number;
  #text: string;
  /** The user changed the current phrase: it stays as they left it. */
  #theirs = false;
  #writing = false;
  readonly #unwatch: () => void;

  constructor(private readonly box: TextBox) {
    this.#text = box.text();
    this.#from = this.#to = box.caret();
    // Places the cursor, and a selection ends: what is spoken or typed next replaces nothing.
    this.#write('', undefined);
    this.#unwatch = box.watch(() => this.#edited());
  }

  close(): void {
    this.#unwatch();
  }

  /** Whether the box still holds the text as dictated and edited. */
  holds(text: string): boolean {
    return text === this.#text;
  }

  /** Shows the current phrase as heard so far. */
  phrase(heard: string): void {
    // A recognizer may end a phrase with an empty result; the words stay.
    if (this.#theirs || !heard) return;
    const text = spaced(heard, this.#text.slice(0, this.#from), this.#text.slice(this.#to));
    if (text === this.#text.slice(this.#from, this.#to)) return;
    const from = this.#from;
    const to = this.#to;
    this.#write(text, (caret) => moveCaret(caret, from, to, text.length));
  }

  /** The current phrase is done; the next one goes after it. */
  next(): void {
    this.#from = this.#to;
    this.#theirs = false;
  }

  #write(text: string, moved?: (caret: number) => number): void {
    this.#writing = true;
    this.box.write(this.#from, this.#to, text, moved);
    this.#writing = false;
    this.#to = this.#from + text.length;
    this.#text = this.box.text();
  }

  #edited(): void {
    if (this.#writing) return;
    const now = this.box.text();
    const e = editBetween(this.#text, now, this.box.caret());
    this.#text = now;
    const grown = e.inserted - (e.to - e.from);
    if (e.to <= this.#from) {
      this.#from += grown;
      this.#to += grown;
    } else if (e.from < this.#to) {
      // With no word of the phrase written yet, there is none to keep.
      if (this.#to > this.#from) this.#theirs = true;
      this.#from = this.#to = Math.max(this.#to, e.to) + grown;
    }
  }
}

/** Why dictation stopped, for the user. */
function explain(error: string, secure: boolean): string {
  switch (error) {
    case 'not-allowed':
      return secure
        ? "The microphone is blocked. Allow it in the browser's settings for this site (the icon next to the address), or in your phone's settings for the app, then tap the mic again."
        : 'The browser allows the microphone only on a secure address. Open the app with https, then tap the mic again.';
    case 'service-not-allowed':
      return 'This browser does not allow speech recognition here.';
    case 'audio-capture':
      return 'No microphone found. Connect one, or close the app that is using it, then tap the mic again.';
    case 'network':
      return 'No connection to the speech service. Check your connection, then tap the mic again.';
    case 'language-not-supported':
      return 'The speech service does not know this kind of English.';
    default:
      return 'Dictation stopped working. Tap the mic to try again.';
  }
}

export interface DictationState {
  /** The box that is being dictated into, or null when the mic is off. */
  listening: TextBox | null;
  /** The last dictation that failed, and why. */
  failed: { box: TextBox; why: string } | null;
}

export interface DictationOptions {
  /** Makes a recognizer. */
  recognizer: () => Recognizer;
  lang: string;
  /** Android hears one phrase at a time: its longer listening repeats words. */
  android: boolean;
  /** Whether the page came over a connection the browser trusts with the microphone. */
  secure: boolean;
  onChange: (state: DictationState) => void;
}

/** One dictation: from a tap on a mic to its end, over as many recognizers as that takes. */
interface Session {
  box: TextBox;
  writer: Writer;
  /** Null between two recognizers. */
  recognizer: Recognizer | null;
  /** The user tapped stop, and only the last correction is still awaited. */
  stopping: boolean;
  /** Whether an earlier recognizer listened, so a refusal now is not about the permission. */
  worked: boolean;
  quickEnds: number;
  /** Ends the listening after silence, or the wait for the last correction. */
  timer?: ReturnType<typeof setTimeout>;
  retry?: ReturnType<typeof setTimeout>;
}

/** Dictates into one box at a time; starting in a new one ends the other. */
export class Dictation {
  #session: Session | null = null;

  constructor(private readonly o: DictationOptions) {}

  start(box: TextBox): void {
    this.abort();
    const s: Session = { box, writer: new Writer(box), recognizer: null, stopping: false, worked: false, quickEnds: 0 };
    this.#session = s;
    this.#show(box);
    this.#awaitWords(s);
    this.#listen(s);
  }

  /** The user is done: the last words may still be corrected. */
  stop(): void {
    const s = this.#session;
    if (!s || s.stopping) return;
    if (!s.recognizer) return this.abort();
    s.stopping = true;
    this.#show(null);
    clearTimeout(s.timer);
    s.timer = setTimeout(() => this.abort(), LAST_WORDS_MS);
    s.recognizer.stop();
  }

  /** Ends at once, for a box that is sent or closed: nothing is written any more. */
  abort(): void {
    const s = this.#session;
    if (s) this.#end(s);
    this.#show(null);
  }

  /** Ends the dictation into this box, if there is one, and forgets why it failed. */
  leave(box: TextBox): void {
    if (this.#session?.box === box) this.abort();
    else if (this.#state.failed?.box === box) this.#show(this.#state.listening);
  }

  /** The box now holds `text`. Anything but dictated or typed text means it was sent or replaced. */
  sync(box: TextBox, text: string): void {
    if (this.#session?.box === box && !this.#session.writer.holds(text)) this.abort();
  }

  #listen(s: Session): void {
    const r = this.o.recognizer();
    r.lang = this.o.lang;
    r.continuous = !this.o.android;
    r.interimResults = true;
    const began = Date.now();
    let heard = false;
    /** How many phrases of this recognizer are done. */
    let done = 0;
    let error: string | null = null;
    r.onresult = ({ results }) => {
      heard = true;
      if (!s.stopping) this.#awaitWords(s);
      if (this.o.android) return s.writer.phrase(androidPhrase(results));
      for (; done < results.length && results[done].isFinal; done++) {
        s.writer.phrase(clean(results[done][0].transcript));
        s.writer.next();
      }
      const rest = Array.from(results).slice(done);
      s.writer.phrase(clean(rest.map((p) => p[0].transcript).join('')));
    };
    r.onerror = (e) => (error = e.error);
    r.onend = () => {
      s.recognizer = null;
      s.writer.next();
      if (s.stopping) return this.#end(s);
      // Another tab or window took the microphone. Android also says so when a phrase just failed.
      if (error === 'aborted' && !this.o.android) return this.abort();
      const quick = !heard && Date.now() - began < QUICK_MS;
      // Android reports a recognizer that is still busy with the last phrase as a missing or refused microphone.
      const passing = error === null || error === 'no-speech' || error === 'aborted' || error === 'audio-capture' || (error === 'not-allowed' && s.worked);
      s.quickEnds = quick ? s.quickEnds + 1 : 0;
      if (!passing || s.quickEnds >= MAX_QUICK_ENDS) return this.#fail(s, error);
      if (!quick) s.worked = true;
      if (quick) s.retry = setTimeout(() => this.#listen(s), RETRY_MS);
      else this.#listen(s);
    };
    s.recognizer = r;
    try {
      r.start();
    } catch {
      this.#fail(s, null);
    }
  }

  #awaitWords(s: Session): void {
    clearTimeout(s.timer);
    s.timer = setTimeout(() => this.stop(), SILENCE_MS);
  }

  #fail(s: Session, error: string | null): void {
    this.#end(s);
    this.#show(null, { box: s.box, why: explain(error ?? '', this.o.secure) });
  }

  #end(s: Session): void {
    this.#session = null;
    clearTimeout(s.timer);
    clearTimeout(s.retry);
    s.writer.close();
    const r = s.recognizer;
    if (!r) return;
    r.onresult = r.onerror = r.onend = null;
    r.abort();
  }

  #state: DictationState = { listening: null, failed: null };

  #show(listening: TextBox | null, failed: DictationState['failed'] = null): void {
    const was = this.#state;
    if (was.listening === listening && was.failed === failed) return;
    this.#state = { listening, failed };
    this.o.onChange(this.#state);
  }
}

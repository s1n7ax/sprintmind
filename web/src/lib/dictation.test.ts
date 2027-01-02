import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { androidPhrase, Dictation, editBetween, englishOf, isAppleMobile, spaced, type DictationState, type Recognizer, type TextBox } from './dictation';

type Heard = [text: string, final?: 'final' | 'guess', confidence?: number];
const results = (...heard: Heard[]) => heard.map(([transcript, kind, confidence = 0.9]) => ({ isFinal: kind === 'final', 0: { transcript, confidence } }));

/** A text box with a selection, which a user can type in. */
class FakeBox implements TextBox {
  #onedit: (() => void) | undefined;
  constructor(
    public value = '',
    public start = value.length,
    public end = start,
  ) {}
  text = () => this.value;
  caret = () => this.end;
  write(from: number, to: number, insert: string, moved: (caret: number) => number = () => from + insert.length) {
    this.value = this.value.slice(0, from) + insert + this.value.slice(to);
    [this.start, this.end] = [moved(this.start), moved(this.end)];
    this.#onedit?.();
  }
  watch(onedit: () => void) {
    this.#onedit = onedit;
    return () => (this.#onedit = undefined);
  }
  /** The user replaces `from` to `to`, or types at the cursor. */
  type(text: string, from = this.start, to = this.end) {
    this.value = this.value.slice(0, from) + text + this.value.slice(to);
    this.start = this.end = from + text.length;
    this.#onedit?.();
  }
}

class FakeRecognizer implements Recognizer {
  lang = '';
  continuous = false;
  interimResults = false;
  onresult: Recognizer['onresult'] = null;
  onerror: Recognizer['onerror'] = null;
  onend: Recognizer['onend'] = null;
  calls: string[] = [];
  start = () => void this.calls.push('start');
  stop = () => void this.calls.push('stop');
  abort = () => void this.calls.push('abort');
  hear = (...heard: Heard[]) => this.onresult?.({ results: results(...heard) });
  end(error?: string) {
    if (error) this.onerror?.({ error });
    this.onend?.();
  }
}

function setup({ android = false, secure = true } = {}) {
  const made: FakeRecognizer[] = [];
  let state: DictationState = { listening: null, failed: null };
  const dictation = new Dictation({
    recognizer: () => {
      const r = new FakeRecognizer();
      made.push(r);
      return r;
    },
    lang: 'en-GB',
    android,
    secure,
    onChange: (s) => (state = s),
  });
  return { dictation, made, state: () => state, mic: () => made[made.length - 1] };
}

beforeEach(() => void vi.useFakeTimers());
afterEach(() => void vi.useRealTimers());

describe('englishOf', () => {
  it('takes the first English region of the device', () => {
    expect(englishOf(['de-DE', 'en', 'en-GB', 'en-US'])).toBe('en-GB');
  });
  it('falls back to US English', () => {
    expect(englishOf(['de-DE', 'en', 'en-150'])).toBe('en-US');
    expect(englishOf([])).toBe('en-US');
  });
});

describe('isAppleMobile', () => {
  const mac = { userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Version/19.0 Safari/605.1.15', platform: 'MacIntel' };
  it.each([
    ['an iPhone', { userAgent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_7 like Mac OS X) CriOS/140.0', platform: 'iPhone', maxTouchPoints: 5 }, true],
    ['an iPad posing as a Mac', { ...mac, maxTouchPoints: 5 }, true],
    ['a Mac', { ...mac, maxTouchPoints: 0 }, false],
    ['an Android phone', { userAgent: 'Mozilla/5.0 (Linux; Android 10; K) Chrome/140.0.0.0', platform: 'Linux armv81', maxTouchPoints: 5 }, false],
  ])('%s', (_, device, expected) => expect(isAppleMobile(device)).toBe(expected));
});

describe('androidPhrase', () => {
  it('replaces guesses that are listed one after the other', () => {
    expect(androidPhrase(results(['I', 'final', 0], ['I scream', 'final', 0], ['ice cream', 'final', 0]))).toBe('ice cream');
  });
  it('replaces a result by one that only extends it', () => {
    expect(androidPhrase(results(['hello', 'final'], ['Hello world', 'final']))).toBe('Hello world');
  });
  it('joins separate results', () => {
    expect(androidPhrase(results(['hello', 'final'], [' how are you', 'guess', 0]))).toBe('hello how are you');
  });
});

describe('editBetween', () => {
  it('uses the cursor to place a repeated character', () => {
    expect(editBetween('aa', 'aaa', 1)).toEqual({ from: 0, to: 0, inserted: 1 });
    expect(editBetween('aa', 'aaa', 3)).toEqual({ from: 2, to: 2, inserted: 1 });
  });
  it('finds a replacement and a deletion', () => {
    expect(editBetween('one two three', 'one 2 three', 5)).toEqual({ from: 4, to: 7, inserted: 1 });
    expect(editBetween('one two', 'one', 3)).toEqual({ from: 3, to: 7, inserted: 0 });
  });
  it('still finds the change when the cursor is elsewhere', () => {
    expect(editBetween('one two three', 'one 2 three', 11)).toEqual({ from: 4, to: 7, inserted: 1 });
  });
});

describe('spaced', () => {
  it.each([
    ['', '', 'hi'],
    ['before', ' after', ' hi'],
    ['before ', 'after', 'hi '],
    ['before', 'after', ' hi '],
    ['line\n', '', 'hi'],
    ['(', ')', 'hi'],
    ['say "', '" now', 'hi'],
    ['said "no"', '', ' hi'],
    ['so', '.', ' hi'],
  ])('between %j and %j', (before, after, expected) => expect(spaced('hi', before, after)).toBe(expected));
});

describe('Dictation', () => {
  it('shows words as they are heard and replaces them by the correction', () => {
    const { dictation, mic, state } = setup();
    const box = new FakeBox();
    dictation.start(box);
    expect(state().listening).toBe(box);
    expect(mic()).toMatchObject({ lang: 'en-GB', continuous: true, interimResults: true, calls: ['start'] });
    mic().hear(['I scream']);
    expect(box.value).toBe('I scream');
    mic().hear(['ice cream'], [' is good']);
    expect(box.value).toBe('ice cream is good');
    mic().hear(['Ice cream is good', 'final']);
    mic().hear(['Ice cream is good', 'final'], [' and cold']);
    expect(box.value).toBe('Ice cream is good and cold');
  });

  it('writes at the cursor, with single spaces, and keeps the text around it', () => {
    for (const at of [6, 7]) {
      const { dictation, mic } = setup();
      const box = new FakeBox('before after', at);
      dictation.start(box);
      mic().hear(['hel']);
      mic().hear(['hello', 'final']);
      mic().hear(['hello', 'final'], ['world', 'final']);
      expect(box.value).toBe('before hello world after');
    }
  });

  it('writes after a selection, which ends', () => {
    const { dictation, mic } = setup();
    const box = new FakeBox('before after', 0, 6);
    dictation.start(box);
    expect([box.start, box.end]).toEqual([6, 6]);
    mic().hear(['hello', 'final']);
    expect(box.value).toBe('before hello after');
    expect([box.start, box.end]).toEqual([12, 12]);
  });

  it('keeps what is typed before, after and right behind the phrase', () => {
    const { dictation, mic } = setup();
    const box = new FakeBox('start');
    dictation.start(box);
    mic().hear(['one']);
    box.type('the ', 0, 0);
    mic().hear(['one two']);
    expect(box.value).toBe('the start one two');
    expect(box.start).toBe(4);
    box.type('!', box.value.length, box.value.length);
    mic().hear(['one two three', 'final']);
    expect(box.value).toBe('the start one two three!');
  });

  it('keeps an edit inside the phrase, and goes on with the next one', () => {
    const { dictation, mic } = setup();
    const box = new FakeBox();
    dictation.start(box);
    mic().hear(['meet on tuesday']);
    box.type('Friday', 8, 15);
    mic().hear(['meet on Tuesday at']);
    mic().hear(['Meet on Tuesday at', 'final'], [' noon']);
    expect(box.value).toBe('meet on Friday noon');
  });

  it('goes on after the user deleted everything', () => {
    const { dictation, mic, state } = setup();
    const box = new FakeBox();
    dictation.start(box);
    mic().hear(['wrong']);
    box.type('', 0, 5);
    mic().hear(['wrong', 'final'], ['right']);
    expect(box.value).toBe('right');
    expect(state().listening).toBe(box);
  });

  it('keeps the words when a result turns empty', () => {
    const { dictation, mic } = setup({ android: true });
    const box = new FakeBox();
    dictation.start(box);
    mic().hear(['hello']);
    mic().hear(['', 'final', 0]);
    expect(box.value).toBe('hello');
  });

  it('listens through pauses, once for every phrase on Android', () => {
    const { dictation, made, mic, state } = setup({ android: true });
    const box = new FakeBox();
    dictation.start(box);
    expect(mic().continuous).toBe(false);
    mic().hear(['First', 'final', 0]);
    mic().hear(['First', 'final', 0], ['First sentence.', 'final']);
    vi.advanceTimersByTime(2000);
    mic().end();
    expect(made).toHaveLength(2);
    vi.advanceTimersByTime(5000);
    mic().end('no-speech');
    mic().hear(['Second one.', 'final']);
    expect(box.value).toBe('First sentence. Second one.');
    expect(state().listening).toBe(box);
  });

  it('a tap on stop still takes the last correction', () => {
    const { dictation, made, mic, state } = setup();
    const box = new FakeBox();
    dictation.start(box);
    mic().hear(['ice scream']);
    dictation.stop();
    expect(state().listening).toBeNull();
    mic().hear(['ice cream', 'final']);
    mic().end();
    expect(box.value).toBe('ice cream');
    expect(made).toHaveLength(1);
  });

  it('gives up on a last correction that never comes', () => {
    const { dictation, mic } = setup();
    dictation.start(new FakeBox());
    dictation.stop();
    vi.advanceTimersByTime(3000);
    expect(mic().calls).toEqual(['start', 'stop', 'abort']);
  });

  it('writes nothing any more once aborted, or once the box was cleared', () => {
    for (const end of ['abort', 'clear'] as const) {
      const { dictation, mic, state } = setup();
      const box = new FakeBox();
      dictation.start(box);
      mic().hear(['hello']);
      dictation.sync(box, 'hello');
      expect(state().listening).toBe(box);
      const { onresult } = mic();
      box.value = '';
      if (end === 'abort') dictation.abort();
      else dictation.sync(box, '');
      expect(mic().calls).toEqual(['start', 'abort']);
      expect(mic().onresult).toBeNull();
      expect(onresult).not.toBeNull();
      expect(state().listening).toBeNull();
      expect(box.value).toBe('');
    }
  });

  it('a clear while the last correction is awaited keeps the box empty', () => {
    const { dictation, mic } = setup();
    const box = new FakeBox();
    dictation.start(box);
    mic().hear(['hello']);
    dictation.stop();
    box.value = '';
    dictation.sync(box, '');
    mic().hear(['hello there', 'final']);
    expect(box.value).toBe('');
  });

  it('starting in another box ends the first', () => {
    const { dictation, made, state } = setup();
    const [a, b] = [new FakeBox(), new FakeBox()];
    dictation.start(a);
    dictation.start(b);
    expect(made[0].calls).toEqual(['start', 'abort']);
    expect(state().listening).toBe(b);
    dictation.leave(a);
    expect(state().listening).toBe(b);
    dictation.leave(b);
    expect(state().listening).toBeNull();
  });

  it('stops after a minute without a word, counted from the last one', () => {
    const { dictation, mic, state } = setup();
    dictation.start(new FakeBox());
    vi.advanceTimersByTime(50_000);
    mic().hear(['hello', 'final']);
    vi.advanceTimersByTime(50_000);
    expect(state().listening).not.toBeNull();
    vi.advanceTimersByTime(10_000);
    expect(state().listening).toBeNull();
    expect(mic().calls).toContain('stop');
  });

  it.each([
    ['not-allowed', /blocked/],
    ['service-not-allowed', /does not allow speech/],
    ['network', /No connection/],
    ['language-not-supported', /English/],
    ['something-new', /stopped working/],
  ])('says why it failed: %s', (error, why) => {
    const { dictation, made, mic, state } = setup();
    const box = new FakeBox('kept');
    dictation.start(box);
    vi.advanceTimersByTime(4000); // the browser asked for permission
    mic().end(error);
    expect(state()).toMatchObject({ listening: null, failed: { box, why: expect.stringMatching(why) } });
    expect(box.value).toBe('kept');
    expect(made).toHaveLength(1);
    dictation.start(box);
    expect(state().failed).toBeNull();
  });

  it('explains a page that is not secure', () => {
    const { dictation, mic, state } = setup({ secure: false });
    dictation.start(new FakeBox());
    mic().end('not-allowed');
    expect(state().failed?.why).toMatch(/https/);
  });

  it('says there is no microphone after a few quick tries', () => {
    const { dictation, made, mic, state } = setup();
    dictation.start(new FakeBox());
    for (let i = 0; i < 3; i++) {
      mic().end('audio-capture');
      vi.advanceTimersByTime(300);
    }
    expect(made).toHaveLength(3);
    expect(state().failed?.why).toMatch(/No microphone/);
  });

  it('gives a busy recognizer another try between phrases', () => {
    const { dictation, made, mic, state } = setup({ android: true });
    const box = new FakeBox();
    dictation.start(box);
    mic().hear(['one', 'final']);
    vi.advanceTimersByTime(2000);
    mic().end();
    mic().end('not-allowed');
    vi.advanceTimersByTime(300);
    expect(made).toHaveLength(3);
    mic().hear(['two', 'final']);
    expect(box.value).toBe('one two');
    expect(state().failed).toBeNull();
  });

  it('does not loop when the recognizer ends at once every time', () => {
    const { dictation, made, mic, state } = setup();
    dictation.start(new FakeBox());
    for (let i = 0; i < 3; i++) {
      mic().end();
      vi.advanceTimersByTime(300);
    }
    expect(made).toHaveLength(3);
    expect(state().failed?.why).toMatch(/stopped working/);
  });

  it('a stop between two tries ends it', () => {
    const { dictation, made, mic, state } = setup();
    dictation.start(new FakeBox());
    mic().end();
    dictation.stop();
    vi.advanceTimersByTime(1000);
    expect(made).toHaveLength(1);
    expect(state()).toEqual({ listening: null, failed: null });
  });

  it('on a computer, leaves the microphone to another window that took it', () => {
    const { dictation, made, mic, state } = setup();
    dictation.start(new FakeBox());
    mic().end('aborted');
    vi.advanceTimersByTime(1000);
    expect(made).toHaveLength(1);
    expect(state()).toEqual({ listening: null, failed: null });
  });
});

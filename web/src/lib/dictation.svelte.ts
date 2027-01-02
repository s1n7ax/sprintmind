// The app's one dictation, as state: which box is listening, and what failed.

import { Dictation, englishOf, isAppleMobile, type DictationState, type Recognizer } from './dictation';

type RecognizerClass = new () => Recognizer;

function recognizerClass(): RecognizerClass | undefined {
  // Apple's open bug: only the first dictation hears anything (https://bugs.webkit.org/show_bug.cgi?id=321436).
  if (isAppleMobile(navigator)) return undefined;
  const w = window as unknown as { SpeechRecognition?: RecognizerClass; webkitSpeechRecognition?: RecognizerClass };
  return w.SpeechRecognition ?? w.webkitSpeechRecognition;
}

const Recognition = recognizerClass();

/** Whether text boxes get a mic button in this browser. */
export const canDictate = Recognition !== undefined;

let state = $state.raw<DictationState>({ listening: null, failed: null });

const dictation = new Dictation({
  recognizer: () => new Recognition!(),
  lang: englishOf(navigator.languages),
  android: /Android/.test(navigator.userAgent),
  secure: window.isSecureContext,
  onChange: (s) => (state = s),
});

/** What the mic buttons show. */
export const dictating = {
  get listening() {
    return state.listening;
  },
  get failed() {
    return state.failed;
  },
};

export default dictation;

// Leaving the app, or the tab, turns the mic off.
if (canDictate) {
  document.addEventListener('visibilitychange', () => document.hidden && dictation.abort());
  window.addEventListener('pagehide', () => dictation.abort());
}

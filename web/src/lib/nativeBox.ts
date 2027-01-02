// A plain text field of the browser, as dictation writes into it.

import type { TextBox } from './dictation';

export function nativeBox(el: HTMLTextAreaElement | HTMLInputElement): TextBox {
  return {
    text: () => el.value,
    caret: () => el.selectionEnd ?? el.value.length,
    write(from, to, insert, moved = () => from + insert.length) {
      const start = moved(el.selectionStart ?? from);
      const end = moved(el.selectionEnd ?? from);
      const changed = el.value.slice(from, to) !== insert;
      if (changed) el.setRangeText(insert, from, to);
      el.setSelectionRange(start, end);
      if (!changed) return;
      // The app hears of the new text as it does of typed text.
      el.dispatchEvent(new InputEvent('input', { bubbles: true, inputType: 'insertText' }));
      // Nobody is moving the cursor of a box without focus, so the newest words come into view here.
      if (document.activeElement !== el && from + insert.length === el.value.length) el.scrollTo(el.scrollWidth, el.scrollHeight);
    },
    watch(onedit) {
      // While capturing, so before the app reacts to the new text.
      el.addEventListener('input', onedit, true);
      return () => el.removeEventListener('input', onedit, true);
    },
  };
}

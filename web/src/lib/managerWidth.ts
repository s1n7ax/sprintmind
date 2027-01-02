// The limits of the Manager panel's width on a computer, in px. Same as the CSS
// of ManagerPanel.svelte, which applies them while the window changes size.

export const MIN_WIDTH = 320;
/** The least the page beside the panel keeps. */
const MIN_PAGE = 560;

/** The widest the panel gets in a window this wide. */
export const maxWidth = (windowWidth: number) => Math.max(MIN_WIDTH, windowWidth - MIN_PAGE);

/** The width of a panel nobody resized. */
const defaultWidth = (windowWidth: number) => Math.min(Math.max(windowWidth * 0.3, 340), 440);

/** The width the panel has when the user chose `chosen`, or nothing. */
export const shownWidth = (chosen: number | null, windowWidth: number) =>
  Math.round(Math.min(Math.max(chosen ?? defaultWidth(windowWidth), MIN_WIDTH), maxWidth(windowWidth)));

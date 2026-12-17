// Entry of the whole-tree chunk ("Mindenki a fán", everybody on one map):
// everything the view needs only while the switch is on. The app fetches it
// with `loadWhole` (everyone.svelte.ts), never on a plain page load.

export { wholeLayout, withFocus } from './layout';
export { anchorTransform, keepInView } from './keep';
export type { GroupLabel, WholeLayout } from './layout';
export { referenceSizes, type ReferenceCardFit, type ReferenceSizes } from './reference-fit';
export { default as Reference } from './Reference.svelte';
export { default as Labels } from './Labels.svelte';
export { arrive, wholeMaps } from './view';
export { announce, cull, edgeLabel, freezeBar, hidden, summary } from './view';
export { default as EdgeWord } from './EdgeWord.svelte';

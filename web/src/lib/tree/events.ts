// What the tree view tells the rest of the app.

import type { GhostKind, TreeLayout } from './engine';

/** A dashed "+ add" card was activated: add this parent to this person. */
export interface AddParentRequest {
  ghost: GhostKind;
  /** The person whose father or mother is to be added. */
  childId: string;
  /** The parent family that has a free place, or null if there is none yet. */
  familyId: string | null;
}

/** A new layout is on the page (`onlayout` of the tree view). */
export interface LayoutReport {
  layout: TreeLayout;
  /** How long the layout engine took, in ms. */
  engineMs: number;
  /** How many of the boxes of the layout are in the page: those near the window. */
  drawn: number;
}

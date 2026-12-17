// What the side panel shows from `GET /api/people/{id}`: the note and the
// last change, kept
// per person for this visit to the tree, so that going back to somebody
// shows their note at once. What is kept is shown for the first frame only:
// the person is asked for again on every settled press, and the answer
// replaces it (another member may have changed or deleted the note).
//
// The panel shows only what is kept for the person in it (the key is the
// person's id), so the note of the person pressed before can never stand
// under the name of the next, whatever order the answers come in. An answer
// about an older revision of the tree never replaces one about a newer.
import type { LastChange, PersonDetails } from './api';

export interface PanelFacts {
  /** The revision of the tree the answer is about. */
  rev: number;
  /** The note, without white space around it; '' when there is none. */
  note: string;
  change: LastChange | null;
}

export type PanelMemory = ReadonlyMap<string, PanelFacts>;

/** How many people are kept (the most recently shown); one entry is a few hundred bytes. */
export const PANEL_MEMORY = 60;

/** The note as the panel shows it: '' for none or only white space. */
export function shownNote(note: string | undefined | null): string {
  return (note ?? '').trim();
}

/** The facts of an answer; `asked` is the tree's revision when it was asked for. */
export function factsOf(answer: PersonDetails, asked: number): PanelFacts {
  return {
    rev: Number.isInteger(answer.rev) ? Math.max(answer.rev, asked) : asked,
    note: shownNote(answer.person.note),
    change: answer.lastChange ?? null,
  };
}

export interface PanelNote {
  /** The text to show ('' for none). */
  text: string;
  /**
   * The tree says there is a note and its text is not in yet: the panel
   * keeps its room (heading and lines), so nothing under it moves when the
   * text comes.
   */
  pending: boolean;
}

/**
 * The note of the panel from what is kept about the person (`kept`), what
 * the tree at revision `rev` says (`expected`: it has a note), and whether
 * the last request for the person failed. What was kept about an older
 * revision stands in until the fresh answer is in, unless the tree already
 * says that the note is gone.
 */
export function panelNote(
  kept: PanelFacts | undefined,
  expected: boolean,
  rev: number,
  failed: boolean,
): PanelNote {
  const fresh = kept !== undefined && kept.rev >= rev;
  const text = kept !== undefined && (fresh || expected) ? kept.note : '';
  return { text, pending: text === '' && expected && !fresh && !failed };
}

/**
 * The memory with the answer about `id` in it (most recent last), unless
 * what is kept already is about a newer revision; the oldest give way
 * beyond `limit`.
 */
export function remember(
  memory: PanelMemory,
  id: string,
  facts: PanelFacts,
  limit = PANEL_MEMORY,
): PanelMemory {
  const kept = memory.get(id);
  if (kept !== undefined && kept.rev > facts.rev) return memory;
  const next = new Map(memory);
  next.delete(id);
  next.set(id, facts);
  for (const old of next.keys()) {
    if (next.size <= limit) break;
    next.delete(old);
  }
  return next;
}

/**
 * The memory without `id` after a failed request asked at revision `asked`:
 * a failed answer shows no note. What came from a request at the same or a
 * newer revision stays (it is not out of date).
 */
export function forget(memory: PanelMemory, id: string, asked: number): PanelMemory {
  const kept = memory.get(id);
  if (kept === undefined || kept.rev >= asked) return memory;
  const next = new Map(memory);
  next.delete(id);
  return next;
}

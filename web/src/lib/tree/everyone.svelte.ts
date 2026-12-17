// The "Mindenki a fán" switch (everybody on one map): off by
// default, remembered for this visit only (sessionStorage), so that a new
// visit, tab or device starts with the usual view. The code of the whole-tree
// view is a chunk of its own, fetched only when it may be needed.

const KEY = 'ft.tree.everyone';

function remembered(): boolean {
  try {
    return window.sessionStorage.getItem(KEY) === '1';
  } catch {
    return false; // no storage (or none allowed): the switch starts off
  }
}

/** Whether everybody is on the tree. One object, so that it can be shared. */
export const everyone = $state({ on: remembered() });

export function setEveryone(on: boolean): void {
  everyone.on = on;
  try {
    if (on) window.sessionStorage.setItem(KEY, '1');
    else window.sessionStorage.removeItem(KEY);
  } catch {
    // Not remembered: the choice lasts until the page is closed.
  }
}

export type WholeModule = typeof import('./whole/whole-tree');

let pending: Promise<WholeModule> | null = null;
let loaded: WholeModule | null = null;

/** The whole-tree chunk, fetched once; a failed fetch (a new version deployed meanwhile) may be tried again. */
export function loadWhole(): Promise<WholeModule> {
  if (!pending) {
    const started = import('./whole/whole-tree');
    pending = started;
    started.then(
      (module) => {
        loaded = module;
      },
      () => {
        if (pending === started) pending = null;
      },
    );
  }
  return pending;
}

/**
 * The chunk if it has arrived already, else null. A tree shown anew (back
 * from search or the person page) with the switch on is then the whole map
 * from its first frame, at the "Középre" place of the centred card, instead
 * of the usual view for a moment and the whole map anchored to it.
 */
export function loadedWhole(): WholeModule | null {
  return loaded;
}

/** Starts fetching the chunk where somebody may soon turn the switch on. */
export function prefetchWhole(): void {
  loadWhole().catch(() => undefined);
}

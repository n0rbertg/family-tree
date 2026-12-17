import { describe, expect, it } from 'vitest';
import {
  clearance,
  FOCUS_CLEARANCE,
  keepFocusClear,
  revealShift,
  type FocusClearEnv,
} from './focus-clear';

describe('clearance', () => {
  const gap = FOCUS_CLEARANCE;

  it('leaves a target alone that is clear of the covers', () => {
    expect(clearance({ top: 200, bottom: 260 }, [80], [700])).toBe(0);
    expect(clearance({ top: 200, bottom: 260 }, [], [])).toBe(0);
  });

  it('scrolls down a target under the save row at the foot', () => {
    // A radio box at 680–740 under a save row that starts at 701.
    expect(clearance({ top: 680, bottom: 740 }, [88], [701])).toBe(740 + gap - 701);
  });

  it('scrolls up a target under the bar at the top', () => {
    expect(clearance({ top: 60, bottom: 120 }, [88], [700])).toBe(60 - gap - 88);
  });

  it('takes the innermost cover on each side', () => {
    expect(clearance({ top: 500, bottom: 560 }, [40, 88], [700, 540])).toBe(560 + gap - 540);
  });

  it('keeps the top of a target that is taller than the room in view', () => {
    // 100 px between the covers, a 300 px target starting just below the bar.
    expect(clearance({ top: 120, bottom: 420 }, [100], [200])).toBe(120 - gap - 100);
    expect(clearance({ top: 100, bottom: 400 }, [100], [200])).toBe(0);
  });
});

describe('revealShift', () => {
  const gap = FOCUS_CLEARANCE;

  it('brings the message under a field into view with it', () => {
    // A 320 x 256 window: the year box at 180–236, its message below, at 244–290.
    expect(revealShift({ top: 180, bottom: 236 }, { top: 244, bottom: 290 }, [0], [256])).toBe(
      290 + gap - 256,
    );
  });

  it('brings the message above a field into view with it', () => {
    // The box is in view at the top, its message just above the window.
    expect(revealShift({ top: 20, bottom: 76 }, { top: -60, bottom: 10 }, [0], [256])).toBe(
      -60 - gap,
    );
  });

  it('keeps the field whole when the two do not fit together', () => {
    // 100 px of room: the field alone, as `clearance` puts it.
    const target = { top: 150, bottom: 206 };
    expect(revealShift(target, { top: 20, bottom: 140 }, [0], [100])).toBe(
      clearance(target, [0], [100]),
    );
  });

  it('is clearance when there is no message', () => {
    expect(revealShift({ top: 680, bottom: 740 }, null, [88], [701])).toBe(740 + gap - 701);
  });
});

describe('keepFocusClear', () => {
  /** A focusable stand-in: `visible` says whether it matches :focus-visible. */
  const element = (name: string, visible = true) =>
    ({
      name,
      matches: (query: string) => query === ':focus-visible' && visible,
    }) as unknown as Element;

  function setUp() {
    let listener: ((event: Event) => void) | null = null;
    const root = {
      addEventListener: (_type: string, run: (event: Event) => void) => {
        listener = run;
      },
      removeEventListener: () => {
        listener = null;
      },
    } as unknown as Pick<Document, 'addEventListener' | 'removeEventListener'>;
    const frame = new Map<number, () => void>();
    let next = 0;
    let active: Element | null = null;
    const moved: string[] = [];
    const env: FocusClearEnv = {
      schedule: (run) => {
        next += 1;
        frame.set(next, run);
        return next;
      },
      cancel: (handle) => frame.delete(handle as number),
      active: () => active,
      move: (target) => moved.push((target as unknown as { name: string }).name),
    };
    const stop = keepFocusClear(root, env);
    return {
      stop,
      moved,
      queued: () => frame.size,
      focus(target: Element) {
        active = target;
        listener?.({ target } as unknown as Event);
      },
      blur() {
        active = null;
      },
      paint() {
        const runs = [...frame.values()];
        frame.clear();
        for (const run of runs) run();
      },
    };
  }

  it('moves the focused element clear after the next frame', () => {
    const page = setUp();
    page.focus(element('link'));
    expect(page.moved).toEqual([]);
    page.paint();
    expect(page.moved).toEqual(['link']);
  });

  it('after several Tab presses within one frame moves only the element focused last', () => {
    // The regression: the link at the top, scrolled under the bar to show
    // the chip, was cleared after the chip and pushed it out of the window.
    const page = setUp();
    page.focus(element('link'));
    page.focus(element('parent'));
    page.focus(element('chip'));
    expect(page.queued()).toBe(1);
    page.paint();
    expect(page.moved).toEqual(['chip']);
  });

  it('moves nothing when the focus has left the element before the frame', () => {
    const page = setUp();
    page.focus(element('link'));
    page.blur();
    page.paint();
    expect(page.moved).toEqual([]);
  });

  it('leaves alone a focus that the keyboard did not bring (no :focus-visible)', () => {
    const page = setUp();
    page.focus(element('clicked', false));
    page.paint();
    expect(page.moved).toEqual([]);
  });

  it('stops watching, and drops a pending move, when stopped', () => {
    const page = setUp();
    page.focus(element('link'));
    page.stop();
    expect(page.queued()).toBe(0);
    page.focus(element('chip'));
    page.paint();
    expect(page.moved).toEqual([]);
  });
});

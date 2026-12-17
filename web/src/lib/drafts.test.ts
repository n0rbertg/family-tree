import { describe, expect, it } from 'vitest';
import { DRAFT_DAYS, Drafts, keptChanges, type DraftStorage } from './drafts';

/** localStorage of a browser, in memory. */
function storage(): DraftStorage & { map: Map<string, string> } {
  const map = new Map<string, string>();
  return {
    map,
    getItem: (key) => map.get(key) ?? null,
    setItem: (key, value) => void map.set(key, value),
    removeItem: (key) => void map.delete(key),
    key: (i) => [...map.keys()][i] ?? null,
    get length() {
      return map.size;
    },
  };
}

const A = 'a0000000001';
const B = 'a0000000002';

describe('drafts of a form', () => {
  it('keep what was typed with the state it was typed against, per account, form and person', () => {
    const drafts = new Drafts(storage(), () => 1000);
    drafts.save(A, 'edit', 'I5', { given: 'István' }, { given: 'Pista' });
    expect(drafts.load(A, 'edit', 'I5')).toEqual({
      base: { given: 'István' },
      fields: { given: 'Pista' },
      saved: 1000,
    });
    expect(drafts.load(A, 'edit', 'I6')).toBeNull();
    expect(drafts.load(B, 'edit', 'I5')).toBeNull();
    drafts.discard(A, 'edit', 'I5');
    expect(drafts.load(A, 'edit', 'I5')).toBeNull();
  });

  it(`are dropped after ${DRAFT_DAYS} days and when they cannot be read`, () => {
    let now = 0;
    const kept = storage();
    const drafts = new Drafts(kept, () => now);
    drafts.save(A, 'edit', 'I5', {}, { given: 'Pista' });
    now = (DRAFT_DAYS + 1) * 24 * 60 * 60 * 1000;
    expect(drafts.load(A, 'edit', 'I5')).toBeNull();
    expect(kept.map.size).toBe(0);
    kept.map.set(`ft.draft.${A}.edit.I7`, '{not json');
    expect(drafts.load(A, 'edit', 'I7')).toBeNull();
    expect(kept.map.size).toBe(0);
  });

  it("of other accounts go when an account signs in, and the account's own when it signs out", () => {
    const kept = storage();
    kept.map.set('ft.lang', 'hu');
    const drafts = new Drafts(kept);
    drafts.save(A, 'edit', 'I5', {}, { given: 'a' });
    drafts.save(A, 'edit', 'I6', {}, { given: 'b' });
    drafts.save(B, 'edit', 'I5', {}, { given: 'c' });
    drafts.keepOnly(B);
    expect([...kept.map.keys()].sort()).toEqual([`ft.draft.${B}.edit.I5`, 'ft.lang']);
    drafts.forget(B);
    expect([...kept.map.keys()]).toEqual(['ft.lang']);
  });

  it('never write a key built from anything but plain ids', () => {
    const kept = storage();
    const drafts = new Drafts(kept);
    drafts.save('a.b', 'edit', 'I5', {}, {});
    drafts.save(A, 'edit', '../x', {}, {});
    expect(kept.map.size).toBe(0);
  });

  it('keep nothing, silently, when the browser keeps nothing', () => {
    const full: DraftStorage = {
      ...storage(),
      setItem: () => {
        throw new Error('QuotaExceededError');
      },
    };
    const drafts = new Drafts(full);
    expect(() => drafts.save(A, 'edit', 'I5', {}, {})).not.toThrow();
    const none = new Drafts(null);
    none.save(A, 'edit', 'I5', {}, {});
    expect(none.load(A, 'edit', 'I5')).toBeNull();
    expect(() => none.keepOnly(A)).not.toThrow();
  });

  it('of two tabs on the same person stay apart: one saving leaves the other in place', () => {
    const kept = storage();
    const first = new Drafts(kept, () => 1000, 't1');
    const second = new Drafts(kept, () => 2000, 't2');
    first.save(A, 'edit', 'I6', { given: 'János' }, { given: 'Jenő' });
    second.save(A, 'edit', 'I6', { given: 'János' }, { given: 'János', place: 'Szeged' });
    expect([...kept.map.keys()].sort()).toEqual([
      `ft.draft.${A}.t1.edit.I6`,
      `ft.draft.${A}.t2.edit.I6`,
    ]);
    // The second tab saves: its draft goes, the first one's stays for a reload.
    second.discard(A, 'edit', 'I6');
    expect(new Drafts(kept, () => 3000, 't1').load(A, 'edit', 'I6')?.fields).toEqual({
      given: 'Jenő',
    });
  });

  it("of another tab are taken over by a tab without its own, the newest first, and moved to the tab's key", () => {
    const kept = storage();
    new Drafts(kept, () => 1000, 't1').save(A, 'edit', 'I6', {}, { given: 'old' });
    new Drafts(kept, () => 2000, 't2').save(A, 'edit', 'I6', {}, { given: 'newer' });
    new Drafts(kept, () => 3000, 't9').save(A, 'edit', 'I7', {}, { given: 'another person' });
    new Drafts(kept, () => 4000, 't9').save(B, 'edit', 'I6', {}, { given: 'another account' });
    const third = new Drafts(kept, () => 5000, 't3');
    expect(third.load(A, 'edit', 'I6')?.fields).toEqual({ given: 'newer' });
    // Typing on keeps it under the new tab's key, and the old copy goes.
    third.save(A, 'edit', 'I6', {}, { given: 'newer!' });
    expect(kept.map.has(`ft.draft.${A}.t2.edit.I6`)).toBe(false);
    expect(kept.map.has(`ft.draft.${A}.t3.edit.I6`)).toBe(true);
    expect(kept.map.has(`ft.draft.${A}.t1.edit.I6`)).toBe(true);
    // Dropped on purpose before it was typed on: the one taken over goes too.
    const fourth = new Drafts(kept, () => 6000, 't4');
    expect(fourth.load(A, 'edit', 'I6')?.fields).toEqual({ given: 'newer!' });
    fourth.discard(A, 'edit', 'I6');
    expect(kept.map.has(`ft.draft.${A}.t3.edit.I6`)).toBe(false);
    // A draft written before tabs had ids is found as well.
    kept.map.clear();
    new Drafts(kept, () => 1000).save(A, 'add-father', 'I30', {}, { given: 'Ferenc' });
    expect(new Drafts(kept, () => 2000, 't5').load(A, 'add-father', 'I30')?.fields).toEqual({
      given: 'Ferenc',
    });
  });

  it('of every tab are swept by account', () => {
    const kept = storage();
    new Drafts(kept, () => 1000, 't1').save(A, 'edit', 'I6', {}, {});
    new Drafts(kept, () => 1000, 't2').save(B, 'edit', 'I6', {}, {});
    new Drafts(kept, () => 1000, 't1').keepOnly(B);
    expect([...kept.map.keys()]).toEqual([`ft.draft.${B}.t2.edit.I6`]);
  });
});

describe('a change kept beside the drafts', () => {
  const SENT = { rev: 4, request: 'r1', body: '{"relation":"child"}', kind: 'added', name: 'A' };

  it('lives under the account, tab and person of the form, apart from its draft', () => {
    const kept = storage();
    const drafts = new Drafts(kept, () => 1000, 't1');
    drafts.save(A, 'add-child', 'I28', {}, { given: 'Bendegúz' });
    drafts.saveSent(A, 'add:I28:child', SENT);
    expect([...kept.map.keys()].sort()).toEqual([
      `ft.draft.${A}.t1.add-child.I28`,
      `ft.draft.${A}.t1.sent-add-child.I28`,
    ]);
    expect(drafts.loadSent(A, 'add:I28:child')).toEqual(SENT);
    expect(drafts.loadSent(B, 'add:I28:child')).toBeNull();
    expect(drafts.loadSent(A, 'add:I29:child')).toBeNull();
    // The draft is read as a draft, the change as a change.
    expect(drafts.load(A, 'add-child', 'I28')?.fields).toEqual({ given: 'Bendegúz' });
    expect(drafts.load(A, 'sent-add-child', 'I28')).toBeNull();
    // Each goes on its own.
    drafts.discard(A, 'add-child', 'I28');
    expect(drafts.loadSent(A, 'add:I28:child')).toEqual(SENT);
    drafts.dropSent(A, 'add:I28:child');
    expect(kept.map.size).toBe(0);
  });

  it(`goes after ${DRAFT_DAYS} days, when unreadable, and with the account's drafts`, () => {
    let now = 0;
    const kept = storage();
    const drafts = new Drafts(kept, () => now);
    drafts.saveSent(A, 'edit:I5', SENT);
    now = (DRAFT_DAYS + 1) * 24 * 60 * 60 * 1000;
    expect(drafts.loadSent(A, 'edit:I5')).toBeNull();
    expect(kept.map.size).toBe(0);
    kept.map.set(`ft.draft.${A}.sent-edit.I5`, '{"saved": 1}');
    expect(drafts.loadSent(A, 'edit:I5')).toBeNull();
    expect(kept.map.size).toBe(0);

    drafts.saveSent(A, 'edit:I5', SENT);
    drafts.saveSent(B, 'edit:I5', SENT);
    // Another account signs in on this browser: A's goes.
    drafts.keepOnly(B);
    expect(drafts.loadSent(A, 'edit:I5')).toBeNull();
    expect(drafts.loadSent(B, 'edit:I5')).toEqual(SENT);
    // B signs out on purpose: B's goes.
    drafts.forget(B);
    expect(kept.map.size).toBe(0);
  });

  it('is taken over by another tab, and moves to its key', () => {
    const kept = storage();
    new Drafts(kept, () => 1000, 't1').saveSent(A, 'add:I28:child', SENT);
    const second = new Drafts(kept, () => 2000, 't2');
    expect(second.loadSent(A, 'add:I28:child')).toEqual(SENT);
    second.saveSent(A, 'add:I28:child', { ...SENT, rev: 5 });
    expect([...kept.map.keys()]).toEqual([`ft.draft.${A}.t2.sent-add-child.I28`]);
    // Answered in a third tab that took it over: gone everywhere.
    const third = new Drafts(kept, () => 3000, 't3');
    expect(third.loadSent(A, 'add:I28:child')).toMatchObject({ rev: 5 });
    third.dropSent(A, 'add:I28:child');
    expect(kept.map.size).toBe(0);
  });

  it('is kept only for keys made of plain ids, and the account is bound', () => {
    const kept = storage();
    const drafts = new Drafts(kept);
    drafts.saveSent(A, 'add:../x:child', SENT);
    drafts.saveSent(A, 'nothing', SENT);
    expect(kept.map.size).toBe(0);
    const forA = keptChanges(drafts, A);
    forA.save('remove:F3:I7', SENT);
    expect([...kept.map.keys()]).toEqual([`ft.draft.${A}.sent-remove-I7.F3`]);
    expect(forA.load('remove:F3:I7')).toEqual(SENT);
    expect(keptChanges(drafts, B).load('remove:F3:I7')).toBeNull();
    forA.drop('remove:F3:I7');
    expect(kept.map.size).toBe(0);
  });
});

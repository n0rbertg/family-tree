// What the second half of the admin area says: every operation of the
// history as a sentence in both languages, every reason a revert skips a
// change, every repair and problem of an import, every refusal of the tree's
// routes, and sizes and times in words. A code the server can send must
// never reach the screen as it is.
import { describe, expect, it } from 'vitest';
import { ApiError } from '../api';
import { messageKeys, type Lang } from '../i18n';
import { failure } from '../messages';
import type { AuditEntry, BackupStatus, HistoryEntry } from './api';
import {
  AUDIT_EVENTS,
  FOLDERS,
  HISTORY_KINDS,
  HISTORY_OPS,
  IMPORT_CODES,
  KEPT_REASONS,
  LOAD_PROBLEMS,
  PROBLEM_CODES,
  REPAIR_CODES,
  SKIP_REASONS,
  SNAPSHOT_REASONS,
  TREE_FAILURE_CODES,
  actorText,
  auditActorText,
  auditEventText,
  auditOutcomeText,
  BACKUP_STAGES,
  backupLines,
  backupStageText,
  bytesText,
  changeShortText,
  dayText,
  durationText,
  folderName,
  historyText,
  keptText,
  loadProblemText,
  namesText,
  photosText,
  problemText,
  problemsOf,
  repairText,
  skipReasonText,
  snapshotCause,
  snapshotTime,
  sourceText,
  treeFailureText,
  usageText,
} from './tree-words';

const LANGS: Lang[] = ['hu', 'en'];
const NOW = new Date(2026, 11, 14, 15, 0);

/** The invented people of the tests. */
const PEOPLE: Record<string, string> = {
  I1: 'Kovács Bendegúz',
  I2: 'Szabó Piroska',
  I3: 'Kovács Zoltán',
  I4: 'Tóth Vilma',
  I5: 'Nagy Ödön',
  I6: 'Balogh Klára',
};
const nameOf = (id: string): string | null => PEOPLE[id] ?? null;

function entry(over: Partial<HistoryEntry> = {}): HistoryEntry {
  return {
    seq: 7,
    time: '2026-12-14T09:42:00Z',
    account: 'a0123456789',
    name: 'Horváth Gizella',
    kind: 'change',
    rev: 7,
    people: ['I1'],
    families: [],
    ...over,
  };
}

/** No placeholder left, no key, no code: a sentence. */
function readable(text: string): void {
  expect(text).not.toBe('');
  expect(text).not.toMatch(/[{}]/);
  expect(text).not.toMatch(/^admin\./);
}

describe('the history as sentences', () => {
  for (const lang of LANGS) {
    it(`says every operation with who and whom (${lang})`, () => {
      const seen = new Set<string>();
      for (const op of HISTORY_OPS) {
        const text = historyText(
          entry({ op, person: 'I1', people: ['I1', 'I2'] }),
          nameOf,
          lang,
          NOW,
        );
        readable(text);
        expect(text).toContain('Horváth Gizella');
        if (op !== 'delete-person') expect(text).toContain('Kovács Bendegúz');
        seen.add(text);
      }
      // Each operation has its own sentence.
      expect(seen.size).toBe(HISTORY_OPS.length);
    });

    it(`says every kind of entry (${lang})`, () => {
      for (const kind of HISTORY_KINDS) {
        const text = historyText(
          entry({ kind, op: kind === 'change' ? 'edit-person' : kind, person: 'I1' }),
          nameOf,
          lang,
          NOW,
        );
        readable(text);
      }
    });

    it(`names a relationship's people, the rest as a count (${lang})`, () => {
      const two = historyText(
        entry({ op: 'remove-relationship', people: ['I1', 'I2'] }),
        nameOf,
        lang,
        NOW,
      );
      expect(two).toContain('Kovács Bendegúz');
      expect(two).toContain('Szabó Piroska');
      const many = historyText(
        entry({ op: 'set-marriage', people: ['I1', 'I2', 'I3', 'I4', 'I5', 'I6', 'I99'] }),
        nameOf,
        lang,
        NOW,
      );
      expect(many).toContain('Tóth Vilma');
      expect(many).not.toContain('Balogh Klára');
      // Four named, then "and 3 more" (two more named, one deleted).
      expect(many).toContain('3');
      readable(many);
    });

    it(`says an unknown operation, a deleted person and the command line (${lang})`, () => {
      readable(historyText(entry({ op: 'something-new' }), nameOf, lang, NOW));
      const gone = historyText(
        entry({ op: 'add-child', person: 'I404', people: ['I404'] }),
        nameOf,
        lang,
        NOW,
      );
      readable(gone);
      expect(gone).not.toContain('I404');
      const cli = historyText(
        entry({ account: 'cli', name: '', op: 'add-person' }),
        nameOf,
        lang,
        NOW,
      );
      expect(cli).not.toContain('cli');
      readable(cli);
      readable(historyText(entry({ account: '', name: '', kind: 'external' }), nameOf, lang, NOW));
    });

    it(`says the moment a restore went back to (${lang})`, () => {
      const text = historyText(
        entry({ kind: 'restore', op: 'restore', note: '20261212T080000.000Z-daily.ged.gz' }),
        nameOf,
        lang,
        NOW,
      );
      readable(text);
      expect(text).toMatch(/12/);
      readable(historyText(entry({ kind: 'restore', op: 'restore' }), nameOf, lang, NOW));
    });

    it(`has a short word for every operation (${lang})`, () => {
      const words = new Set(HISTORY_OPS.map((op) => changeShortText(op, lang)));
      expect(words.size).toBe(HISTORY_OPS.length);
      readable(changeShortText('unknown', lang));
    });
  }

  it('reads the moment of a snapshot from its name', () => {
    expect(snapshotTime('20261213T090000.123Z-forced-import.ged.gz')).toBe(
      '2026-12-13T09:00:00.123Z',
    );
    expect(snapshotTime('bad')).toBeNull();
  });

  it('lists names with "és" and "and"', () => {
    expect(namesText(['A', 'B', 'C'], 'hu')).toBe('A, B és C');
    expect(namesText(['A', 'B'], 'en')).toBe('A and B');
    expect(namesText([], 'en')).toBe('');
  });

  it('says who did it', () => {
    expect(actorText('a1', 'Fekete Imre', 'hu')).toBe('Fekete Imre');
    readable(actorText('a1', '', 'hu'));
    readable(actorText('server', '', 'en'));
  });
});

describe('every code has its sentence', () => {
  for (const lang of LANGS) {
    const keys = new Set(messageKeys(lang));

    it(`a revert's skip reasons (${lang})`, () => {
      const texts = new Set(SKIP_REASONS.map((reason) => skipReasonText(reason, lang)));
      expect(texts.size).toBe(SKIP_REASONS.length);
      for (const text of texts) readable(text);
      expect(texts.has(skipReasonText('new-reason', lang))).toBe(false);
      for (const reason of SKIP_REASONS) expect(keys.has(`admin.revert.skip.${reason}`)).toBe(true);
    });

    it(`an import's repairs, with how many (${lang})`, () => {
      for (const code of REPAIR_CODES) {
        expect(keys.has(`admin.mend.${code}`)).toBe(true);
        readable(repairText({ stage: 'gedcom', code, count: 3 }, lang));
      }
      readable(repairText({ stage: 'tree', code: 'whatever', count: 2 }, lang));
      expect(repairText({ stage: 'tree', code: 'uid-added', count: 312 }, lang)).toContain('312');
    });

    it(`the problems of a tree, naming its people (${lang})`, () => {
      for (const code of PROBLEM_CODES) {
        expect(keys.has(`admin.problem.${code}`)).toBe(true);
        readable(problemText({ code, severity: 'error', records: [] }, lang));
      }
      const named = problemText(
        { code: 'ancestor-cycle', severity: 'error', records: ['I3', 'I1', 'F9'] },
        lang,
        nameOf,
      );
      expect(named).toContain(
        lang === 'hu' ? 'Kovács Zoltán és Kovács Bendegúz' : 'Kovács Zoltán and Kovács Bendegúz',
      );
      readable(problemText({ code: 'novel', severity: 'error', records: [] }, lang));
    });

    it(`why the file is not accepted (${lang})`, () => {
      for (const code of LOAD_PROBLEMS) {
        expect(keys.has(`admin.loadProblem.${code}`)).toBe(true);
        readable(loadProblemText(code, lang));
      }
      readable(loadProblemText('novel', lang));
      expect(loadProblemText('', lang)).toBe('');
    });

    it(`the refusals of import, restore, revert and repair (${lang})`, () => {
      const generic = treeFailureText(lang, failure('something-else'));
      for (const code of [...IMPORT_CODES, ...TREE_FAILURE_CODES]) {
        const text = treeFailureText(lang, failure(code));
        readable(text);
        expect(text, code).not.toBe(generic);
      }
      const busy = treeFailureText(
        lang,
        failure('import-busy', new ApiError(429, 'import-busy', { retryAfter: 5 })),
      );
      expect(busy).toContain('5');
      const big = treeFailureText(lang, failure('import-too-large'));
      expect(big).toContain('20');
      expect(big).toContain('32');
      const gone = treeFailureText(
        lang,
        failure('not-found', new ApiError(404, 'not-found', { field: 'snapshot' })),
      );
      expect(gone).not.toBe(treeFailureText(lang, failure('not-found')));
      const photo = treeFailureText(
        lang,
        failure('not-found', new ApiError(404, 'not-found', { field: 'photo' })),
      );
      expect(photo).not.toBe(gone);
    });

    it(`why a photo was kept (${lang})`, () => {
      const texts = new Set(KEPT_REASONS.map((reason) => keptText({ reason, snapshots: 2 }, lang)));
      expect(texts.size).toBe(KEPT_REASONS.length);
      for (const text of texts) readable(text);
      expect(keptText({ reason: 'snapshot', snapshots: 2 }, lang)).toContain('2');
      readable(keptText({ reason: 'new' }, lang));
    });

    it(`the causes of snapshots (${lang})`, () => {
      const causes = new Set([
        snapshotCause({ kind: 'daily' }, lang),
        ...SNAPSHOT_REASONS.map((reason) => snapshotCause({ kind: 'forced', reason }, lang)),
      ]);
      expect(causes.size).toBe(SNAPSHOT_REASONS.length + 1);
      for (const cause of causes) readable(cause);
      readable(snapshotCause({ kind: 'forced', reason: 'novel' }, lang));
    });

    it(`the folders of the storage (${lang})`, () => {
      const names = new Set(FOLDERS.map((folder) => folderName(folder, lang)));
      expect(names.size).toBe(FOLDERS.length);
      readable(folderName('novel', lang));
    });

    it(`every event of the audit log (${lang})`, () => {
      const texts = new Set(AUDIT_EVENTS.map((event) => auditEventText(event, lang)));
      expect(texts.size).toBe(AUDIT_EVENTS.length);
      for (const text of texts) readable(text);
      readable(auditEventText('novel', lang));
      readable(auditOutcomeText('refused', lang));
      readable(auditOutcomeText('failed', lang));
      expect(auditOutcomeText('ok', lang)).toBe('');
      const base: AuditEntry = {
        seq: 1,
        time: '2026-12-14T09:00:00Z',
        event: 'sign-in',
        outcome: 'ok',
      };
      readable(auditActorText(base, () => null, lang));
      expect(auditActorText({ ...base, actor: 'a1' }, () => 'Fekete Imre', lang)).toBe(
        'Fekete Imre',
      );
      readable(auditActorText({ ...base, actor: 'a1' }, () => null, lang));
      readable(auditActorText({ ...base, actor: 'cli' }, () => null, lang));
    });
  }

  it('reads the problems of a refusal', () => {
    const error = new ApiError(422, 'repair-failed', {
      problems: [{ code: 'ancestor-cycle', records: ['I1'] }, 'junk', { nope: 1 }],
    });
    expect(problemsOf(error)).toEqual([{ code: 'ancestor-cycle', records: ['I1'] }]);
    expect(problemsOf(new Error('x'))).toEqual([]);
  });
});

/** The words with ordinary spaces (a number and its unit are held together by a no-break space). */
const plain = (text: string) => text.replace(/\u00a0/g, ' ');

describe('sizes and times in words', () => {
  it('says sizes as people do', () => {
    expect(plain(bytesText(512, 'hu'))).toBe('512 bájt');
    expect(plain(bytesText(512, 'en'))).toBe('512 bytes');
    expect(plain(bytesText(2048, 'en'))).toBe('2 kB');
    expect(plain(bytesText(1.5 * 1024 * 1024, 'hu'))).toBe('1,5 MB');
    expect(plain(bytesText(1.5 * 1024 * 1024, 'en'))).toBe('1.5 MB');
    expect(plain(bytesText(20 * 1024 * 1024, 'en'))).toBe('20 MB');
    expect(plain(bytesText(3 * 1024 * 1024 * 1024, 'hu'))).toBe('3 GB');
    expect(plain(bytesText(-5, 'en'))).toBe('0 bytes');
  });

  it('says how long, in at most two units', () => {
    expect(plain(durationText(30, 'hu'))).toBe('kevesebb mint egy perc');
    expect(plain(durationText(60, 'en'))).toBe('1 minute');
    expect(plain(durationText(2 * 3600 + 5 * 60, 'hu'))).toBe('2 óra 5 perc');
    expect(plain(durationText(3 * 86400 + 4 * 3600 + 59, 'en'))).toBe('3 days 4 hours');
    expect(plain(durationText(86400, 'en'))).toBe('1 day');
  });

  it('says a day of the calendar', () => {
    expect(dayText('2027-01-12T12:00:00Z', 'hu')).toContain('2027');
    expect(dayText('2027-01-12T12:00:00Z', 'en')).toContain('2027');
    expect(dayText('nonsense', 'en')).toBe('');
  });

  it('says the use of the storage with its share', () => {
    const mib = 1024 * 1024;
    expect(plain(usageText(512 * mib, 1024 * mib, 'en'))).toBe('512 MB of 1 GB (50%)');
    expect(plain(usageText(512 * mib, 0, 'hu'))).toBe('Felhasználva: 512 MB');
    expect(plain(photosText(1, 'en'))).toBe('1 photo');
    expect(plain(photosText(3, 'en'))).toBe('3 photos');
    expect(plain(photosText(3, 'hu'))).toBe('3 fénykép');
  });

  it('says where a file came from', () => {
    expect(
      sourceText({ system: 'GRAMPS', version: '5.1.6', product: '', gedcom: '5.5.1' }, 'en'),
    ).toBe('Made by: GRAMPS 5.1.6; format: GEDCOM 5.5.1.');
    readable(sourceText({ system: '', version: '', product: '', gedcom: '' }, 'hu'));
    readable(sourceText({ system: '', version: '', product: '', gedcom: '5.5.1' }, 'hu'));
  });
});

describe('the backup in sentences', () => {
  const base: BackupStatus = { expected: true, overdue: false };

  for (const lang of LANGS) {
    it(`says ok, failed, off-site and overdue (${lang})`, () => {
      const ok = backupLines(
        {
          ...base,
          lastOk: '2026-12-14T03:00:00Z',
          lastOffsiteOk: '2026-12-14T03:05:00Z',
          last: { time: '2026-12-14T03:00:00Z', outcome: 'ok', offsite: 'ok' },
          due: '2026-12-16T03:00:00Z',
        },
        lang,
        NOW,
      );
      expect(ok).toHaveLength(3);
      for (const line of ok) readable(line);

      const none = backupLines(
        {
          ...base,
          lastOk: '2026-12-14T03:00:00Z',
          last: { time: '2026-12-14T03:00:00Z', outcome: 'ok' },
        },
        lang,
        NOW,
      );
      expect(none).toContain(
        lang === 'hu'
          ? 'A távoli másolat még nincs beállítva.'
          : 'The off-site copy is not set up yet.',
      );

      const failed = backupLines(
        {
          ...base,
          overdue: true,
          lastOk: '2026-12-10T03:00:00Z',
          last: { time: '2026-12-14T03:00:00Z', outcome: 'failed', offsite: 'failed' },
          offsiteFailing: true,
        },
        lang,
        NOW,
      );
      expect(failed).toHaveLength(4);
      for (const line of failed) readable(line);

      // Where a failed run stopped, and what a good one kept: codes and
      // counts only (docs/API.md, "The site's status"), in words.
      const stages = new Set<string>();
      for (const stage of BACKUP_STAGES) {
        const lines = backupLines(
          {
            ...base,
            lastOk: '2026-12-10T03:00:00Z',
            last: { time: '2026-12-14T03:00:00Z', outcome: 'failed', stage },
          },
          lang,
          NOW,
        );
        const said = backupStageText(stage, lang);
        readable(said);
        expect(lines).toContain(said);
        stages.add(said);
      }
      expect(stages.size).toBe(BACKUP_STAGES.length);
      expect(backupStageText('a-new-step', lang)).toBe(backupStageText('unknown', lang));
      const counted = backupLines(
        {
          ...base,
          lastOk: '2026-12-14T03:00:00Z',
          last: {
            time: '2026-12-14T03:00:00Z',
            outcome: 'ok',
            bundles: 14,
            photos: 1203,
            bundleBytes: 734003,
          },
        },
        lang,
        NOW,
      );
      const counts = counted.find((line) => line.includes('1203'));
      expect(counts, counted.join(' | ')).toBeDefined();
      readable(counts!);
      expect(counts).toContain('14');
      expect(counts).toContain(bytesText(734003, lang));
      // A good run without the counts (an older host script) says nothing of them.
      expect(none.some((line) => line.includes('{'))).toBe(false);
      expect(none).toHaveLength(counted.length - 1);

      expect(backupLines(null, lang, NOW)).toHaveLength(1);
      readable(backupLines({ expected: false, overdue: false }, lang, NOW)[0]!);
      readable(backupLines({ expected: true, overdue: false }, lang, NOW)[0]!);
    });
  }
});

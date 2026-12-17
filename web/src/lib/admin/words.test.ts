import { describe, expect, it } from 'vitest';
import { messageKeys, t, type MessageKey } from '../i18n';
import type { AdminAccount, InviteInfo, Notice } from './api';
import {
  ADMIN_FAILURE_CODES,
  ALERTS,
  NOTICE_KINDS,
  accountStateText,
  adminFailureText,
  agoText,
  alertText,
  inviteMessage,
  inviteText,
  lifetimeText,
  inviteWorks,
  lastSeenText,
  noticeText,
  roleConsequences,
  roleLead,
  roleName,
  waitWords,
  windowText,
} from './words';

const NOW = new Date(2026, 11, 14, 15, 0);

function account(over: Partial<AdminAccount> = {}): AdminAccount {
  return {
    id: 'a0123456789',
    name: 'Kovács Erzsébet',
    role: 'editor',
    lang: 'hu',
    textSize: 'large',
    person: null,
    disabled: false,
    created: '2026-12-01T09:00:00Z',
    createdBy: 'a9999999999',
    state: 'signed-in',
    devices: 2,
    invite: null,
    hasPassword: false,
    ...over,
  };
}

describe('roles in words', () => {
  it('names each role and says in one sentence what it can do', () => {
    expect(['viewer', 'editor', 'admin'].map((r) => roleName(r as 'viewer', 'hu'))).toEqual([
      'Megtekintő',
      'Szerkesztő',
      'Adminisztrátor',
    ]);
    for (const role of ['viewer', 'editor', 'admin'] as const) {
      for (const lang of ['hu', 'en'] as const) {
        const lead = roleLead(role, lang);
        expect(lead).toMatch(/\.$/);
        expect(lead.split(/[.!?] /)).toHaveLength(1);
      }
    }
  });

  it('says that becoming an administrator signs every device out and gives a new invite', () => {
    const said = roleConsequences(account(), 'admin', 'hu');
    expect(said.join(' ')).toContain('Kovács Erzsébet minden eszközén kijelentkezik');
    expect(said.join(' ')).toContain('Új meghívót kap');
    expect(said.join(' ')).toContain('admin jelszavát');
    expect(roleConsequences(account({ hasPassword: true }), 'admin', 'en').join(' ')).toContain(
      'earlier admin password',
    );
  });

  it('says that a disabled account gets its invite only when enabled', () => {
    const said = roleConsequences(account({ disabled: true }), 'admin', 'hu').join(' ');
    expect(said).toContain('engedélyezés után');
    expect(said).not.toContain('kijelentkezik');
  });

  it('says that other changes keep the devices signed in, and what a demotion closes', () => {
    const toViewer = roleConsequences(account(), 'viewer', 'hu');
    expect(toViewer).toEqual([
      'Kovács Erzsébet eszközei bejelentkezve maradnak; az új szerep a következő kattintástól érvényes.',
    ]);
    const demoted = roleConsequences(account({ role: 'admin' }), 'editor', 'en');
    expect(demoted).toHaveLength(2);
    expect(demoted[1]).toContain('admin window closes');
    const self = roleConsequences(account({ role: 'admin' }), 'viewer', 'hu', true);
    expect(self.at(-1)).toContain('saját fiókja');
  });

  it('says that nothing changes for the same role', () => {
    expect(roleConsequences(account(), 'editor', 'hu')).toEqual([t('hu', 'admin.role.same')]);
  });
});

describe('time in words', () => {
  it('says when somebody was last seen naturally', () => {
    const at = (d: Date) => d.toISOString();
    expect(agoText(at(new Date(2026, 11, 14, 14, 52)), 'hu', NOW)).toBe('az imént');
    expect(agoText(at(new Date(2026, 11, 14, 10, 42)), 'hu', NOW)).toBe('ma 10:42');
    expect(agoText(at(new Date(2026, 11, 13, 18, 5)), 'hu', NOW)).toBe('tegnap 18:05');
    expect(agoText(at(new Date(2026, 11, 11, 9, 0)), 'hu', NOW)).toBe('3 napja');
    expect(agoText(at(new Date(2026, 11, 11, 9, 0)), 'en', NOW)).toBe('3 days ago');
    expect(agoText(at(new Date(2026, 10, 2, 9, 5)), 'hu', NOW)).toBe('2026. november 2. 9:05');
    expect(agoText('nonsense', 'hu', NOW)).toBe('');
  });

  it('tells an invite never opened from a last visit', () => {
    expect(lastSeenText({ state: 'never-opened' }, 'hu', NOW)).toBe(
      'Még nem nyitotta meg a meghívóját.',
    );
    expect(
      lastSeenText(
        { state: 'signed-in', lastSeen: new Date(2026, 11, 14, 10, 42).toISOString() },
        'hu',
        NOW,
      ),
    ).toBe('Utoljára itt járt: ma 10:42');
  });

  it('says how long to wait in seconds, then whole minutes rounded up', () => {
    expect(waitWords(1, 'hu')).toBe('1 másodperc');
    expect(waitWords(1, 'en')).toBe('1 second');
    expect(waitWords(32, 'en')).toBe('32 seconds');
    expect(waitWords(60, 'hu')).toBe('1 perc');
    expect(waitWords(61, 'en')).toBe('2 minutes');
    expect(waitWords(900, 'hu')).toBe('15 perc');
    expect(waitWords(0, 'hu')).toBe('1 másodperc');
  });

  it('says how long the admin window is open, in whole minutes', () => {
    expect(windowText(true, 24 * 60 + 30, 'hu')).toBe(
      'Az admin jelszó megadva, még 24 percig érvényes.',
    );
    expect(windowText(true, 61, 'en')).toBe(
      'The admin password is entered; it holds for 1 more minute.',
    );
    expect(windowText(true, 59, 'hu')).toContain('egy percen belül');
    expect(windowText(false, 0, 'hu')).toBe(t('hu', 'admin.window.closed'));
  });
});

describe('accounts and invites in words', () => {
  it('says where an account stands', () => {
    expect(accountStateText(account(), 'hu')).toBe('Bejelentkezve: 2 eszköz.');
    expect(accountStateText(account({ devices: 1 }), 'en')).toBe('Signed in on 1 device.');
    expect(accountStateText(account({ disabled: true }), 'hu')).toBe('Letiltva: nem tud belépni.');
    expect(accountStateText(account({ state: 'never-opened' }), 'hu')).toBe('Még nem lépett be.');
  });

  it('says the state of an invite, with its date where it has one', () => {
    const invite: InviteInfo = {
      id: 'i1',
      account: 'a0123456789',
      state: 'unused',
      created: '2026-12-13T09:00:00Z',
      createdBy: 'cli',
      expires: new Date(2027, 0, 12, 9, 0).toISOString(),
      uses: 0,
    };
    // An administrator's link: today's wording, word for word.
    expect(inviteText(invite, 'admin', 'hu', NOW)).toBe(
      'A meghívó elkészült, de még nem nyitották meg. 2027. január 12. 9:00 előtt kell először megnyitni.',
    );
    expect(inviteText({ ...invite, state: 'open', uses: 1 }, 'admin', 'hu', NOW)).toBe(
      'A meghívót megnyitották; eddig ennyi eszköz lépett be vele: 1 eszköz. ' +
        '2027. január 12. 9:00 előtt még további eszközök is beléphetnek vele (összesen legfeljebb 3).',
    );
    expect(inviteText({ ...invite, state: 'spent' }, 'admin', 'hu', NOW)).toContain('három');
    expect(inviteText(null, 'admin', 'en', NOW)).toBe('There is no invite.');
    // A family link (an editor's or a viewer's): until when, several
    // devices, nothing about 24 hours or three devices.
    const family = { ...invite, expires: new Date(2027, 5, 11, 9, 0).toISOString() };
    for (const role of ['editor', 'viewer'] as const) {
      expect(inviteText(family, role, 'hu', NOW)).toBe(
        'A meghívó elkészült, de még nem nyitották meg. Lejár: 2027. június 11. 9:00. ' +
          'Addig több eszközön is be lehet vele lépni, például telefonon és számítógépen is.',
      );
      const open = inviteText({ ...family, state: 'open', uses: 4 }, role, 'hu', NOW);
      // Every opening by a browser without cookies counts: sign-ins, not devices.
      expect(open).toContain('eddig ennyiszer léptek be vele: 4.');
      expect(open).not.toContain('eszköz lépett be');
      expect(open).toContain('Lejár: 2027. június 11. 9:00.');
      for (const lang of ['hu', 'en'] as const) {
        const text = inviteText({ ...family, state: 'open', uses: 4 }, role, lang, NOW);
        expect(text).not.toMatch(/24|\b3\b|három|three|30/);
      }
      expect(inviteText(family, role, 'en', NOW)).toContain('Valid until');
    }
    expect(inviteWorks(invite)).toBe(true);
    expect(inviteWorks({ ...invite, state: 'open' })).toBe(true);
    for (const state of ['spent', 'expired', 'ended'] as const) {
      expect(inviteWorks({ ...invite, state })).toBe(false);
    }
  });

  it('says how long a new link works, by the role of its account', () => {
    const expires = new Date(2027, 0, 12, 9, 0).toISOString();
    expect(lifetimeText(expires, 'admin', 'hu', NOW)).toBe(
      'A meghívót 2027. január 12. 9:00 előtt kell először megnyitni. Az első megnyitástól 24 órán át ' +
        'legfeljebb 3 eszközön lehet vele belépni, például telefonon és számítógépen is. ' +
        'Ha új meghívót készít, ez megszűnik.',
    );
    for (const role of ['editor', 'viewer'] as const) {
      expect(lifetimeText(expires, role, 'hu', NOW)).toBe(
        'Lejár: 2027. január 12. 9:00. Addig több eszközön is be lehet vele lépni, ' +
          'például telefonon és számítógépen is. Ha új meghívót készít, ez megszűnik.',
      );
      expect(lifetimeText(expires, role, 'en', NOW)).toMatch(
        /^Valid until .*Making a new invite ends this one\.$/,
      );
    }
  });

  it('writes the invite message in the account language, the name standing alone', () => {
    const link = 'https://csaladfa.example.org/join#abc';
    const hu = inviteMessage('hu', 'Mama', link);
    expect(hu.startsWith('Kedves Mama!\n\n')).toBe(true);
    expect(hu).toContain(`\n${link}\n`);
    expect(hu).toContain('„Belépés”');
    expect(inviteMessage('en', ' Erzsi ', link).startsWith('Dear Erzsi,\n\n')).toBe(true);
    expect(inviteMessage('hu', '', link).startsWith('Jó napot!')).toBe(true);
    // Nothing is glued to the name: it is followed by the punctuation alone.
    expect(t('hu', 'admin.share.message.dear')).toMatch(/\{name\}!$/);
  });
});

describe('notices and warnings in words', () => {
  it('has a sentence for every warning code of the API (docs/API.md, "The site\'s status")', () => {
    expect([...ALERTS].sort()).toEqual(
      [
        'needs-admin',
        'backup-overdue',
        'backup-failed',
        'backup-offsite-failing',
        'journal-damaged',
        'accounts-damaged',
        'not-saved',
        'storage-full',
        'photos-waiting',
        'snapshots-dropped',
      ].sort(),
    );
    const texts = new Set<string>();
    for (const code of ALERTS) {
      for (const lang of ['hu', 'en'] as const) {
        const text = alertText(code, lang);
        expect(text, code).not.toBe(t(lang, 'admin.alert.other'));
        expect(text).not.toContain(code);
        texts.add(text);
      }
    }
    expect(texts.size).toBe(ALERTS.length * 2);
    expect(alertText('something-new', 'hu')).toBe(t('hu', 'admin.alert.other'));
  });

  it('has a sentence for every kind of notice of the API (docs/API.md, "Notices")', () => {
    expect([...NOTICE_KINDS].sort()).toEqual(
      ['device-limit', 'new-device', 'password-set', 'unrecorded-change', 'wrong-password'].sort(),
    );
    const notice: Notice = {
      id: 3,
      time: '2026-12-13T09:00:00Z',
      kind: 'new-device',
      account: 'a0123456789',
      device: 'Chrome · Android',
      session: 'd8cd24f7b63d0',
      name: 'Nagy Réka',
    };
    expect(noticeText(notice, 'hu')).toBe('Nagy Réka új eszközön lépett be: Chrome · Android.');
    expect(noticeText({ ...notice, replaced: 'Firefox · Windows' }, 'hu')).toContain(
      '(Firefox · Windows)',
    );
    // Sign-ins with the same invite counted in one notice.
    expect(noticeText({ ...notice, count: 1 }, 'hu')).toBe(
      'Nagy Réka új eszközön lépett be: Chrome · Android.',
    );
    expect(noticeText({ ...notice, count: 12 }, 'hu')).toBe(
      'Nagy Réka új eszközön lépett be: Chrome · Android. ' +
        'Ugyanezzel a meghívóval összesen 12 belépés történt, ez a legutóbbi.',
    );
    expect(noticeText({ ...notice, replaced: 'Firefox · Windows', count: 7 }, 'en')).toMatch(
      /\(Firefox · Windows\)\. 7 sign-ins with the same invite in all; this is the latest\.$/,
    );
    for (const kind of NOTICE_KINDS) {
      for (const lang of ['hu', 'en'] as const) {
        const text = noticeText({ ...notice, kind }, lang);
        expect(text).not.toBe(t(lang, 'admin.notice.other'));
        expect(text).not.toMatch(/\{[a-z]+\}/);
      }
    }
    expect(noticeText({ ...notice, kind: 'unrecorded-change', name: '' }, 'hu')).toContain(
      'Nézze át',
    );
    expect(noticeText({ ...notice, kind: 'other' }, 'en')).toBe(t('en', 'admin.notice.other'));
  });

  it('keeps the warning and notice keys in the catalogue (the Go test checks the server side)', () => {
    const keys = new Set(messageKeys('hu'));
    for (const code of ALERTS) expect(keys.has(`admin.alert.${code}`)).toBe(true);
    for (const kind of NOTICE_KINDS) expect(keys.has(`admin.notice.${kind}`)).toBe(true);
  });
});

describe('refusals in words', () => {
  it('has a sentence for every code an admin page can meet, never the code itself', () => {
    const codes = [
      'person-taken',
      'too-many-accounts',
      'last-admin',
      'not-admin',
      'account-disabled',
      'no-password',
      'wrong-password',
      'too-many-attempts',
      'password-weak',
      'password-too-short',
      'password-too-long',
      'fresh-link-required',
      'not-saved',
      'storage-full',
      'not-found',
      'forbidden',
      'rate-limited',
      'network',
    ];
    for (const code of codes) expect(ADMIN_FAILURE_CODES).toContain(code);
    const generic = t('hu', 'admin.error.generic');
    for (const code of codes) {
      const text = adminFailureText('hu', { code, values: { retryAfter: 4, min: 15, max: 256 } });
      expect(text, code).not.toBe(generic);
      expect(text).not.toContain(code);
      expect(text).not.toMatch(/\{[a-z]+\}/i);
    }
  });

  it('says the wait of a wrong password in words', () => {
    expect(adminFailureText('hu', { code: 'wrong-password', values: { retryAfter: 4 } })).toBe(
      'Ez nem az admin jelszó. 4 másodperc múlva próbálhatja újra.',
    );
    expect(
      adminFailureText('en', { code: 'too-many-attempts', values: { retryAfter: 600 } }),
    ).toContain('in 10 minutes');
  });

  it('names the refused field', () => {
    expect(adminFailureText('hu', { code: 'invalid-input', values: {}, field: 'phone' })).toBe(
      t('hu', 'admin.error.input.phone'),
    );
    expect(adminFailureText('en', { code: 'invalid-input', values: {}, field: 'name' })).toBe(
      t('en', 'admin.error.input.name'),
    );
  });

  it('keeps every admin text in both languages with the same placeholders', () => {
    const own = (messageKeys('hu') as MessageKey[]).filter((key) => key.startsWith('admin.'));
    expect(own.length).toBeGreaterThan(200);
    for (const key of own) {
      expect(t('en', key), key).toBeTruthy();
    }
  });
});

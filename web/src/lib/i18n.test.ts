import { describe, expect, it } from 'vitest';
import en from '../../../internal/i18n/en.json';
import hu from '../../../internal/i18n/hu.json';
import { DEFAULT_LANG, LANGS, format, messageKeys, pickLang, t, type MessageKey } from './i18n';
// The admin area's sentences, as its chunk adds them: these tests read every key.
import './admin/messages';

describe('message catalogues', () => {
  it('have Hungarian as the default language', () => {
    expect(DEFAULT_LANG).toBe('hu');
    expect(LANGS[0]).toBe('hu');
  });

  it('have exactly the same keys in every language', () => {
    expect(Object.keys(en).sort()).toEqual(Object.keys(hu).sort());
    for (const lang of LANGS) {
      expect(messageKeys(lang)).toEqual(messageKeys(DEFAULT_LANG));
    }
  });

  it('hold every key of the JSON files once both parts are loaded', () => {
    expect(messageKeys('hu')).toEqual(Object.keys(hu).sort());
    expect(messageKeys('en')).toEqual(Object.keys(en).sort());
    for (const key of Object.keys(hu) as MessageKey[]) {
      expect(t('hu', key)).toBe(hu[key]);
      expect(t('en', key)).toBe(en[key]);
    }
  });

  it('keep a counted number on the line of its word ("41 személy", "3 gyermek")', () => {
    const counts = (messageKeys(DEFAULT_LANG) as MessageKey[]).filter(
      (key) => key === 'search.all' || key.startsWith('count.'),
    );
    expect(counts.length).toBeGreaterThan(8);
    for (const key of counts) {
      for (const lang of LANGS) {
        expect(t(lang, key), `${lang}: ${key}`).toMatch(/\{n\}\u00a0/);
      }
    }
  });

  it('return the site name in both languages', () => {
    expect(t('hu', 'site.name')).toBe('Családfa');
    expect(t('en', 'site.name')).toBe('Family Tree');
  });

  it('have the same {placeholders} in every language', () => {
    const placeholders = (text: string) => [...text.matchAll(/\{[a-zA-Z]+\}/g)].map(String).sort();
    for (const key of messageKeys(DEFAULT_LANG) as MessageKey[]) {
      for (const lang of LANGS) {
        expect(placeholders(t(lang, key)), `${lang}: ${key}`).toEqual(
          placeholders(t(DEFAULT_LANG, key)),
        );
      }
    }
  });

  it('never write an article or suffix meant to fit any word, such as "a(z)"', () => {
    for (const key of messageKeys('hu') as MessageKey[]) {
      expect(t('hu', key), key).not.toMatch(/\b[Aa]\(z\)|\w\([a-zé]{1,3}\)/u);
    }
  });

  it('name each language in that language, whatever the page is in', () => {
    for (const lang of LANGS) {
      expect(t(lang, 'lang.hu')).toBe('Magyar');
      expect(t(lang, 'lang.en')).toBe('English');
    }
  });
});

describe('format', () => {
  it('puts a name in as it is, without a suffix', () => {
    expect(format('hu', 'invite.expired.title', { name: 'Kovács Mária' })).toBe(
      'Kedves Kovács Mária, ez a meghívó lejárt.',
    );
    expect(format('en', 'invite.expired.title', { name: 'Mária Kovács' })).toBe(
      'Dear Mária Kovács, this invitation has expired.',
    );
  });

  it('takes numbers, and leaves a placeholder without a value visible', () => {
    expect(format('hu', 'error.passwordShort', { min: 15 })).toContain('legalább 15 karakter');
    expect(format('hu', 'error.passwordShort', {})).toContain('{min}');
  });

  it('does not read a value as a pattern', () => {
    expect(format('hu', 'home.title', { name: '{name} $& $1' })).toBe('Üdvözöljük, {name} $& $1!');
  });

  it('writes the full stop once when a date that ends in one closes the sentence', () => {
    expect(format('hu', 'admin.trash.until', { date: '2027. január 13.' })).toBe(
      'Végleg törlődik: 2027. január 13.',
    );
    expect(format('en', 'admin.trash.until', { date: '13 January 2027' })).toMatch(
      /13 January 2027\.$/,
    );
    // The same in every sentence that ends with a date.
    expect(format('hu', 'admin.trash.keptBySnapshot', { n: 2, date: '2027. január 13.' })).toBe(
      'Mentett állapot tartalmazza (2), ezért addig megmarad, amíg az megvan; legkorábban ekkor törlődik: 2027. január 13.',
    );
  });
});

describe('the language before sign-in', () => {
  it('is Hungarian when nothing says otherwise', () => {
    expect(pickLang({})).toBe('hu');
    expect(pickLang({ search: '', languages: ['de-DE', 'fr'], chosen: null })).toBe('hu');
  });

  it("follows the browser's languages, the most wanted that the site speaks", () => {
    expect(pickLang({ languages: ['en-GB', 'hu'] })).toBe('en');
    expect(pickLang({ languages: ['de', 'hu-HU', 'en'] })).toBe('hu');
    expect(pickLang({ languages: ['EN'] })).toBe('en');
  });

  it('lets the address win over the browser (the forward from family.example.org adds lang=en)', () => {
    expect(pickLang({ search: '?lang=en', languages: ['hu-HU'] })).toBe('en');
    expect(pickLang({ search: '?x=1&lang=hu', languages: ['en-US'] })).toBe('hu');
    expect(pickLang({ search: '?lang=de', languages: ['en-US'] })).toBe('en');
  });

  it("lets the visitor's own earlier choice win over both", () => {
    expect(pickLang({ chosen: 'hu', search: '?lang=en', languages: ['en'] })).toBe('hu');
    expect(pickLang({ chosen: 'xx', search: '?lang=en', languages: ['hu'] })).toBe('en');
  });
});

import { describe, expect, it } from 'vitest';
import { readArrival, telHref } from './arrival';
import { passwordLength } from './password';
import { birthYear } from './start';

const TOKEN = 'Example_Token-0123456789abcdefghijklmnopqrs';

describe('the address the page was opened with', () => {
  it('gives the token of an invite link and an address without it', () => {
    expect(readArrival({ pathname: '/join', search: '', hash: `#${TOKEN}` })).toEqual({
      join: true,
      token: TOKEN,
      clean: '/join',
    });
  });

  it('keeps the language hint of the forward from the English address', () => {
    expect(readArrival({ pathname: '/join', search: '?lang=en', hash: `#${TOKEN}` })).toEqual({
      join: true,
      token: TOKEN,
      clean: '/join?lang=en',
    });
  });

  it('drops what a messaging app glued to the end of the link', () => {
    expect(readArrival({ pathname: '/join', search: '', hash: `#${TOKEN}.` }).token).toBe(TOKEN);
    expect(readArrival({ pathname: '/join', search: '', hash: `#${TOKEN})%20` }).token).toBe(TOKEN);
  });

  it('cleans the address also when the fragment holds no token', () => {
    expect(readArrival({ pathname: '/join', search: '', hash: '#!' })).toEqual({
      join: true,
      token: '',
      clean: '/join',
    });
    expect(readArrival({ pathname: '/join', search: '', hash: `#${'a'.repeat(201)}` })).toEqual({
      join: true,
      token: '',
      clean: '/join',
    });
  });

  it('has nothing to do on the join page without a fragment, or on any other page', () => {
    expect(readArrival({ pathname: '/join', search: '', hash: '' })).toEqual({
      join: true,
      token: '',
      clean: null,
    });
    expect(readArrival({ pathname: '/', search: '', hash: `#${TOKEN}` })).toEqual({
      join: false,
      token: '',
      clean: null,
    });
  });
});

describe('small rules of the forms', () => {
  it('makes a tel: address from a number as people write it', () => {
    expect(telHref('+36 30 123 4567')).toBe('tel:+36301234567');
    expect(telHref('06-30/123-4567')).toBe('tel:06301234567');
    expect(telHref('(1) 234 5678 +')).toBe('tel:12345678');
    expect(telHref('nincs')).toBe('');
    expect(telHref('')).toBe('');
  });

  it('counts the characters of a password as the server does', () => {
    expect(passwordLength('lila tehén repül az égen')).toBe(24);
    // "é" typed as e + combining accent is one character after normalisation.
    expect(passwordLength('é')).toBe(1);
    expect(passwordLength('👍🏽')).toBe(2);
  });

  it('reads the year of birth: empty, four digits, not in the future', () => {
    expect(birthYear('', 2026)).toBe(0);
    expect(birthYear('  ', 2026)).toBe(0);
    expect(birthYear(' 1946 ', 2026)).toBe(1946);
    expect(birthYear('2026', 2026)).toBe(2026);
    expect(birthYear('2027', 2026)).toBeNull();
    expect(birthYear('46', 2026)).toBeNull();
    expect(birthYear('0946', 2026)).toBeNull();
    expect(birthYear('19a6', 2026)).toBeNull();
  });
});

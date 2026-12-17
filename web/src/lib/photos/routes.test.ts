import { describe, expect, it } from 'vitest';
import { parseRoute, routePath, type Route } from '../router.svelte';

const PHOTO = '3f9a'.padEnd(64, 'c');

describe('the addresses of the photo screens', () => {
  it('give "Fénykép hozzáadása" and a photo large their own addresses, and back', () => {
    const routes: Route[] = [
      { name: 'photoAdd', id: 'I12' },
      { name: 'photoView', id: 'I12', photo: PHOTO },
    ];
    for (const route of routes) {
      expect(parseRoute(routePath(route))).toEqual(route);
    }
    expect(routePath({ name: 'photoAdd', id: 'I12' })).toBe('/person/I12/photo');
    expect(routePath({ name: 'photoView', id: 'I12', photo: PHOTO })).toBe(
      `/person/I12/photos/${PHOTO}`,
    );
  });

  it('take nothing but a photo id after /photos/', () => {
    expect(parseRoute(`/person/I12/photos/${PHOTO.toUpperCase()}`).name).toBe('missing');
    expect(parseRoute(`/person/I12/photos/${PHOTO.slice(1)}`).name).toBe('missing');
    expect(parseRoute('/person/I12/photos').name).toBe('missing');
    expect(parseRoute(`/person/I12/photos/${PHOTO}/x`).name).toBe('missing');
    expect(parseRoute('/person/I12/photo/x').name).toBe('missing');
  });
});

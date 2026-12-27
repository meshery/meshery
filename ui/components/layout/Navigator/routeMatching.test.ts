import { describe, expect, it } from 'vitest';
import { getRoutePathname, isRouteActive } from './routeMatching';

describe('routeMatching', () => {
  it('extracts pathname without query string or fragment', () => {
    expect(getRoutePathname('/settings?tab=general#security')).toBe('/settings');
    expect(getRoutePathname('/configuration/catalog#top')).toBe('/configuration/catalog');
    expect(getRoutePathname('')).toBe('/');
    expect(getRoutePathname(undefined)).toBe('/');
  });

  it('preserves fragment-specific matching for non-adapter routes', () => {
    expect(isRouteActive('/settings#security', '/settings#security')).toBe(true);
    expect(isRouteActive('/settings#notifications', '/settings#security')).toBe(false);
    expect(isRouteActive('/settings', '/settings#security')).toBe(false);
    expect(isRouteActive('/settings#security', '/settings')).toBe(false);
    expect(isRouteActive('/settings#', '/settings')).toBe(true);
  });

  it('ignores irrelevant query parameters on non-adapter and fragment routes', () => {
    expect(isRouteActive('/configuration/catalog?page=2&sort=asc', '/configuration/catalog')).toBe(
      true,
    );
    expect(isRouteActive('/settings?tab=general#security', '/settings#security')).toBe(true);
    expect(isRouteActive('/settings?tab=general#notifications', '/settings#security')).toBe(false);
  });

  it('retains adapter-query identity matching for encoded locations and irrelevant query params', () => {
    const location = 'http://localhost:10000/istio?env=dev&mode=a#1';
    const encoded = encodeURIComponent(location);
    const href = `/management/adapter?adapter=${encoded}`;

    expect(isRouteActive(href, href)).toBe(true);
    expect(isRouteActive(`/management/adapter?foo=1&adapter=${encoded}&bar=2`, href)).toBe(true);
    expect(isRouteActive(`/management/adapter?adapter=${encoded}#details`, href)).toBe(true);
    expect(
      isRouteActive(
        '/management/adapter?adapter=meshery-istio:10000',
        '/management/adapter?adapter=meshery-istio%3A10000',
      ),
    ).toBe(true);
    expect(isRouteActive('/management/adapter?adapter=meshery-linkerd%3A10001', href)).toBe(false);
    expect(isRouteActive(`/management/adapter?adapter=${encoded}`, '/management/adapter')).toBe(
      false,
    );
    expect(isRouteActive('/management/adapter', '/management/adapter')).toBe(true);
    expect(isRouteActive('/management/adapter?foo=1', undefined)).toBe(false);
  });
});

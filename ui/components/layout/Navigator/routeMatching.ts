export const getRoutePathname = (route: string | undefined) =>
  (route || '').split('#')[0].split('?')[0] || '/';

export const isRouteActive = (currentRoute: string | undefined, href: string | undefined) => {
  if (!href) return false;

  const current = currentRoute || '';
  const [, currentQuery = ''] = current.split('#')[0].split('?');
  const [, hrefQuery = ''] = href.split('#')[0].split('?');

  if (getRoutePathname(current) !== getRoutePathname(href)) return false;

  const hrefParams = new URLSearchParams(hrefQuery);
  const hrefAdapter = hrefParams.get('adapter');
  if (hrefAdapter !== null) {
    const currentParams = new URLSearchParams(currentQuery);
    return currentParams.get('adapter') === hrefAdapter;
  }

  const currentParams = new URLSearchParams(currentQuery);
  return currentParams.get('adapter') === null;
};

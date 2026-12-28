const splitRoute = (route: string | undefined) => {
  const value = route || '';
  const hashIndex = value.indexOf('#');
  const withoutHash = hashIndex === -1 ? value : value.slice(0, hashIndex);
  const fragment = hashIndex === -1 ? '' : value.slice(hashIndex + 1);
  const queryIndex = withoutHash.indexOf('?');
  const pathname = (queryIndex === -1 ? withoutHash : withoutHash.slice(0, queryIndex)) || '/';
  const query = queryIndex === -1 ? '' : withoutHash.slice(queryIndex + 1);
  return { pathname, query, fragment };
};

export const getRoutePathname = (route: string | undefined) => splitRoute(route).pathname;

export const isRouteActive = (currentRoute: string | undefined, href: string | undefined) => {
  if (!href) return false;

  const current = splitRoute(currentRoute);
  const target = splitRoute(href);

  if (current.pathname !== target.pathname) return false;

  const hrefParams = new URLSearchParams(target.query);
  const hrefAdapter = hrefParams.get('adapter');
  const currentParams = new URLSearchParams(current.query);
  if (hrefAdapter !== null) {
    return currentParams.get('adapter') === hrefAdapter;
  }

  if (currentParams.get('adapter') !== null) {
    return false;
  }

  return current.fragment === target.fragment;
};

// The server checks the URL with Go's url.Parse (buildLoadTestTargets in
// server/handlers/load_test_handler.go), which rejects input that the browser's
// URL parser quietly repairs. The form submits the text as typed, so these are
// checked on the raw input before parsing:
// - the scheme with both slashes and a non-empty authority (`http:/host`,
//   `http:\\host` and `http:///path` would be repaired)
// - no whitespace, backslash or control character anywhere
// - an authority of printable ASCII with no `%`: `http://%65xample.com` would be
//   decoded, and Unicode in the host would be mapped or dropped (a soft hyphen or
//   a fullwidth letter, for example) while the server gets it as typed. A host in
//   another script can be entered in its `xn--` form.
// - only the userinfo characters Go allows (`user^name@host` would be encoded)
// - every `%` in the path or fragment starts an escape (`/100%` does not)
// The groups are the authority, the path and the fragment.
const RAW_URL = /^https?:\/\/([^/?#]*)([^?#]*)(?:\?[^#]*)?(?:#(.*))?$/i;
const FORBIDDEN = /[\s\\\p{Cc}]/u;
const AUTHORITY = /^[!-$&-~]+$/; // printable ASCII except `%`
const USERINFO = /^[a-z0-9\-._~!$&'()*+,;=:@]*$/i;
const BAD_ESCAPE = /%(?![0-9a-f]{2})/i;

// The parser accepts hosts that can never resolve, such as `exa!mple.com` or
// `example..com`, so each label of a hostname is checked after parsing: 1 to 63
// letters, digits or hyphens, with no hyphen at either end, as the old pattern
// required. One trailing dot (a fully qualified name such as `example.com.`) is
// allowed, as before. IP addresses are already checked by the parser.
const HOST_LABEL = /^[a-z0-9-]{1,63}$/;
const isHostLabel = (label: string) =>
  HOST_LABEL.test(label) && !label.startsWith('-') && !label.endsWith('-');

export const URLValidator = (url: unknown): boolean => {
  if (typeof url !== 'string' || FORBIDDEN.test(url)) {
    return false;
  }
  const match = RAW_URL.exec(url);
  if (!match) {
    return false;
  }
  const [, authority, path, fragment = ''] = match;
  // Everything up to the last `@` is userinfo; with no `@` this is empty.
  const userinfo = authority.slice(0, authority.lastIndexOf('@') + 1);
  if (
    !AUTHORITY.test(authority) ||
    !USERINFO.test(userinfo) ||
    BAD_ESCAPE.test(path) ||
    BAD_ESCAPE.test(fragment)
  ) {
    return false;
  }

  try {
    const { hostname } = new URL(url);
    if (hostname.startsWith('[')) {
      return true;
    }
    const name = hostname.endsWith('.') ? hostname.slice(0, -1) : hostname;
    return name.length <= 253 && name.split('.').every(isHostLabel);
  } catch {
    return false;
  }
};

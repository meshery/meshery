// The URL parser repairs input such as `http:/host`, `http:\\host`, embedded
// spaces and backslashes later in the URL, so the scheme with both slashes and
// the absence of whitespace and backslashes are checked as typed before parsing.
const HTTP_URL_PREFIX = /^https?:\/\//i;

// The parser accepts hosts that can never resolve, such as `exa!mple.com` or
// `example..com`, so each label of a hostname is checked after parsing: 1 to 63
// letters, digits or hyphens, with no hyphen at either end, as the old pattern
// required. One trailing dot (a fully qualified name such as `example.com.`) is
// allowed, as before. IP addresses are already checked by the parser.
const HOST_LABEL = /^[a-z0-9-]{1,63}$/;
const isHostLabel = (label: string) =>
  HOST_LABEL.test(label) && !label.startsWith('-') && !label.endsWith('-');

export const URLValidator = (url: unknown): boolean => {
  if (typeof url !== 'string' || !HTTP_URL_PREFIX.test(url) || /[\s\\]/.test(url)) {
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

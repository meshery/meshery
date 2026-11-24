// The URL parser repairs input such as `http:/host`, `http:\\host` and embedded
// spaces, so the scheme with both slashes and the absence of whitespace are
// checked as typed before parsing.
const HTTP_URL_PREFIX = /^https?:\/\//i;

export const URLValidator = (url: unknown): boolean => {
  if (typeof url !== 'string' || !HTTP_URL_PREFIX.test(url) || /\s/.test(url)) {
    return false;
  }

  try {
    new URL(url);
    return true;
  } catch {
    return false;
  }
};

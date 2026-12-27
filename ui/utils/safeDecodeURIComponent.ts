/**
 * `decodeURIComponent` that never throws.
 *
 * Use it for values that are usually URI-encoded but are not guaranteed to be,
 * such as stored form data written by another client. A string that is not a
 * valid encoding (for example plain text containing "100%") is returned
 * unchanged instead of throwing `URIError`.
 */
export function safeDecodeURIComponent(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

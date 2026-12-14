/**
 * Safely parses a JSON string, returning `null` on empty strings or invalid JSON.
 * Non-string inputs are returned as-is when they are non-null objects, or `null` otherwise.
 */
export function safeJsonParse(value?: unknown) {
  if (typeof value !== 'string') {
    return value && typeof value === 'object' ? value : null;
  }
  const trimmed = value.trim();
  if (!trimmed) {
    return null;
  }
  try {
    return JSON.parse(trimmed);
  } catch {
    return null;
  }
}

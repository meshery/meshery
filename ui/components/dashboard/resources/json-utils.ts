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

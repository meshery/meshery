import { safeJsonParse } from '../../../utils/json-utils';

export function parseResourceAttribute(val: unknown): Record<string, unknown> | null {
  // Some callers/tests pass pre-parsed attribute objects directly instead of JSON strings.
  if (typeof val === 'object' && val !== null && !Array.isArray(val)) {
    return val as Record<string, unknown>;
  }
  if (typeof val !== 'string' || val.trim() === '') {
    return null;
  }
  const parsed = safeJsonParse(val);
  return typeof parsed === 'object' && parsed !== null && !Array.isArray(parsed)
    ? (parsed as Record<string, unknown>)
    : null;
}

export function formatDualStackAddresses(primary: unknown, list: unknown): string {
  const seen = new Set<string>();

  const addIfPresent = (candidate: unknown) => {
    if (typeof candidate !== 'string') {
      return;
    }
    const trimmed = candidate.trim();
    if (trimmed) {
      seen.add(trimmed);
    }
  };

  addIfPresent(primary);

  if (Array.isArray(list)) {
    for (const entry of list) {
      if (typeof entry === 'string') {
        addIfPresent(entry);
      } else if (typeof entry === 'object' && entry !== null) {
        addIfPresent((entry as { ip?: unknown }).ip);
      }
    }
  }

  return Array.from(seen).join(', ');
}

export function formatNodeAddresses(
  addresses: unknown,
  addressType: 'InternalIP' | 'ExternalIP',
): string {
  if (!Array.isArray(addresses)) {
    return '';
  }

  const seen = new Set<string>();
  for (const entry of addresses) {
    if (typeof entry !== 'object' || entry === null) {
      continue;
    }
    const record = entry as { type?: unknown; address?: unknown };
    if (record.type === addressType && typeof record.address === 'string') {
      const trimmed = record.address.trim();
      if (trimmed) {
        seen.add(trimmed);
      }
    }
  }

  return Array.from(seen).join(', ');
}

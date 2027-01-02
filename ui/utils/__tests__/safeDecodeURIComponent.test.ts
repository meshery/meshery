import { describe, expect, it } from 'vitest';
import { safeDecodeURIComponent } from '../safeDecodeURIComponent';

describe('safeDecodeURIComponent', () => {
  it('decodes a valid URI component', () => {
    expect(safeDecodeURIComponent(encodeURIComponent('100% uptime & more'))).toBe(
      '100% uptime & more',
    );
  });

  it.each(['100%', '%', '50% off', '%E0%A4%A'])(
    'returns malformed input %j unchanged instead of throwing',
    (value) => {
      expect(safeDecodeURIComponent(value)).toBe(value);
    },
  );

  it('leaves text without escape sequences unchanged', () => {
    expect(safeDecodeURIComponent('plain text')).toBe('plain text');
  });
});

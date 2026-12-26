import { describe, expect, it } from 'vitest';
import { formatDualStackAddresses, formatNodeAddresses, parseResourceAttribute } from './ip-utils';

describe('ip-utils', () => {
  it('shows both dual-stack Pod IPs once each and preserves single-address output', () => {
    expect(formatDualStackAddresses('10.0.0.1', [{ ip: '10.0.0.1' }, { ip: '2001:db8::1' }])).toBe(
      '10.0.0.1, 2001:db8::1',
    );

    expect(formatDualStackAddresses('10.0.0.1', [{ ip: '10.0.0.1' }])).toBe('10.0.0.1');
    expect(formatDualStackAddresses('10.0.0.1', undefined)).toBe('10.0.0.1');
  });

  it('shows dual-stack Service clusterIPs and preserves headless None output', () => {
    expect(formatDualStackAddresses('10.96.0.1', ['10.96.0.1', 'fd00::1'])).toBe(
      '10.96.0.1, fd00::1',
    );
    expect(formatDualStackAddresses('None', ['None'])).toBe('None');
    expect(formatDualStackAddresses(undefined, undefined)).toBe('');
  });

  it('collects all unique Node addresses for each address type', () => {
    const addresses = [
      { type: 'InternalIP', address: '10.0.0.1' },
      { type: 'InternalIP', address: '2001:db8::10' },
      { type: 'InternalIP', address: '10.0.0.1' },
      { type: 'ExternalIP', address: '34.1.2.3' },
      { type: 'ExternalIP', address: '2001:db8::20' },
    ];
    expect(formatNodeAddresses(addresses, 'InternalIP')).toBe('10.0.0.1, 2001:db8::10');
    expect(formatNodeAddresses(addresses, 'ExternalIP')).toBe('34.1.2.3, 2001:db8::20');
  });

  it('safely parses attribute payloads', () => {
    expect(parseResourceAttribute('{"podIP":"10.0.0.1"}')).toEqual({ podIP: '10.0.0.1' });
    expect(parseResourceAttribute('{bad')).toBeNull();
    expect(parseResourceAttribute('')).toBeNull();
  });
});

import { describe, it, expect, vi, afterEach } from 'vitest';
import {
  getSessionStorage,
  getSessionStorageItem,
  removeSessionStorageItem,
  setSessionStorageItem,
} from '../sessionStorage';

describe('sessionStorage helpers', () => {
  const originalDescriptor = Object.getOwnPropertyDescriptor(window, 'sessionStorage');

  afterEach(() => {
    if (originalDescriptor) {
      Object.defineProperty(window, 'sessionStorage', originalDescriptor);
    }
    window.sessionStorage.clear();
    vi.restoreAllMocks();
  });

  it('reads, writes, and removes items when sessionStorage is available', () => {
    expect(getSessionStorage()).toBe(window.sessionStorage);
    expect(setSessionStorageItem('currentOrg', '{"id":"org-1"}')).toBe(true);
    expect(getSessionStorageItem('currentOrg')).toBe('{"id":"org-1"}');
    expect(removeSessionStorageItem('currentOrg')).toBe(true);
    expect(getSessionStorageItem('currentOrg')).toBeNull();
  });

  it('returns null/false instead of throwing when window.sessionStorage throws SecurityError', () => {
    Object.defineProperty(window, 'sessionStorage', {
      configurable: true,
      get() {
        const err = new Error('Access denied');
        err.name = 'SecurityError';
        throw err;
      },
    });

    expect(getSessionStorage()).toBeNull();
    expect(getSessionStorageItem('currentOrg')).toBeNull();
    expect(getSessionStorageItem('keys')).toBeNull();
    expect(setSessionStorageItem('currentOrg', '{"id":"org-1"}')).toBe(false);
    expect(removeSessionStorageItem('keys')).toBe(false);
  });

  it('returns null/false instead of throwing when storage methods throw', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('get failed');
    });
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      const err = new Error('Quota exceeded');
      err.name = 'QuotaExceededError';
      throw err;
    });
    vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(() => {
      throw new Error('remove failed');
    });

    expect(getSessionStorageItem('currentOrg')).toBeNull();
    expect(setSessionStorageItem('currentOrg', '{"id":"org-1"}')).toBe(false);
    expect(removeSessionStorageItem('keys')).toBe(false);
  });

  it('evicts a stale value when a write fails', () => {
    window.sessionStorage.setItem('currentOrg', '{"id":"old-org"}');
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      const err = new Error('Quota exceeded');
      err.name = 'QuotaExceededError';
      throw err;
    });

    expect(setSessionStorageItem('currentOrg', '{"id":"new-org"}')).toBe(false);
    expect(window.sessionStorage.getItem('currentOrg')).toBeNull();
  });
});

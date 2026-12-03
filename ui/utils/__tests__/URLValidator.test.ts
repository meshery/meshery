import { describe, expect, it } from 'vitest';
import { URLValidator } from '../URLValidator';

describe('URLValidator', () => {
  it('accepts http URLs with a domain', () => {
    expect(URLValidator('http://example.com')).toBe(true);
  });

  it('accepts https URLs with a domain', () => {
    expect(URLValidator('https://example.com')).toBe(true);
    expect(URLValidator('https://example.com/path/to/something')).toBe(true);
  });

  it('accepts localhost with no domain suffix', () => {
    expect(URLValidator('http://localhost')).toBe(true);
    expect(URLValidator('http://localhost:9081')).toBe(true);
  });

  it('accepts URLs with an IPv4 or IPv6 address', () => {
    expect(URLValidator('http://127.0.0.1:8080')).toBe(true);
    expect(URLValidator('http://192.168.0.1')).toBe(true);
    expect(URLValidator('http://[::1]:8080/')).toBe(true);
  });

  it('accepts URLs with query strings and fragments', () => {
    expect(URLValidator('https://example.com/path?x=1&y=2')).toBe(true);
    expect(URLValidator('https://example.com/path#section')).toBe(true);
  });

  it('accepts valid URLs the old pattern rejected (#7013)', () => {
    expect(URLValidator('http://localhost:8888/api/vote?choice=:joy:')).toBe(true);
    expect(URLValidator('https://example.com/search?q=a,b')).toBe(true);
    expect(URLValidator('https://example.com/a:b')).toBe(true);
    expect(URLValidator('https://user@example.com/')).toBe(true);
  });

  it('is case-insensitive about the scheme', () => {
    expect(URLValidator('HTTPS://example.com')).toBe(true);
  });

  it('rejects URLs without a protocol', () => {
    expect(URLValidator('example.com')).toBe(false);
    expect(URLValidator('www.example.com')).toBe(false);
  });

  it('rejects protocols the performance test cannot target', () => {
    expect(URLValidator('ftp://example.com')).toBe(false);
    expect(URLValidator('ws://example.com')).toBe(false);
    expect(URLValidator('file:///home/user')).toBe(false);
    expect(URLValidator('nats://example.com:4222')).toBe(false);
    expect(URLValidator('tcp://example.com:9000')).toBe(false);
  });

  it('rejects malformed URLs the parser would otherwise repair', () => {
    expect(URLValidator('not a url')).toBe(false);
    expect(URLValidator('http:/missing-slash.com')).toBe(false);
    expect(URLValidator('http:\\\\example.com')).toBe(false);
    expect(URLValidator('http://example.com\\path')).toBe(false);
    expect(URLValidator('http://')).toBe(false);
  });

  it('rejects invalid hosts and ports', () => {
    expect(URLValidator('http://256.256.256.256')).toBe(false);
    expect(URLValidator('http://example.com:65536')).toBe(false);
  });

  it('rejects hostnames the parser accepts but that cannot resolve', () => {
    expect(URLValidator('http://exa!mple.com')).toBe(false);
    expect(URLValidator('http://example..com')).toBe(false);
    expect(URLValidator('http://.example.com')).toBe(false);
    expect(URLValidator('http://-example.com')).toBe(false);
    expect(URLValidator('http://example-.com')).toBe(false);
    expect(URLValidator(`http://${'a'.repeat(64)}.com`)).toBe(false);
    expect(URLValidator('http://my_service:8080')).toBe(false);
  });

  it('accepts hostnames with hyphens and the longest valid label', () => {
    expect(URLValidator('http://my-service.default.svc.cluster.local:8080')).toBe(true);
    expect(URLValidator(`http://${'a'.repeat(63)}.com`)).toBe(true);
  });

  it('accepts a fully qualified hostname with one trailing dot', () => {
    expect(URLValidator('http://example.com.')).toBe(true);
    expect(URLValidator('http://my-service.default.svc.cluster.local.:8080')).toBe(true);
    expect(URLValidator('http://example.com..')).toBe(false);
  });

  it('rejects whitespace anywhere in the URL', () => {
    expect(URLValidator(' http://example.com')).toBe(false);
    expect(URLValidator('http://example.com ')).toBe(false);
    expect(URLValidator('http://example.com/a b')).toBe(false);
  });

  it('rejects long hostile input, and returns quickly (#21848)', () => {
    const start = performance.now();
    expect(URLValidator('http://' + 'a'.repeat(50000) + '!')).toBe(false);
    expect(performance.now() - start).toBeLessThan(1000);
  });

  it('rejects empty, missing and non-string input without throwing', () => {
    expect(URLValidator('')).toBe(false);
    expect(URLValidator(undefined)).toBe(false);
    expect(URLValidator(null)).toBe(false);
    expect(URLValidator(123)).toBe(false);
    expect(URLValidator({})).toBe(false);
    expect(URLValidator([])).toBe(false);
    expect(URLValidator(true)).toBe(false);
    expect(URLValidator(false)).toBe(false);
  });
});

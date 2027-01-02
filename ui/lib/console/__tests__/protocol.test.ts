import { afterEach, describe, expect, it } from 'vitest';
import { consoleSocketUrl } from '../protocol';

const originalLocation = window.location;

function setLocation(protocol: string, host: string) {
  Object.defineProperty(window, 'location', {
    value: { protocol, host },
    writable: true,
    configurable: true,
  });
}

afterEach(() => {
  Object.defineProperty(window, 'location', {
    value: originalLocation,
    writable: true,
    configurable: true,
  });
});

describe('consoleSocketUrl', () => {
  it('uses wss: when the page uses https:', () => {
    setLocation('https:', 'meshery.local');

    const url = consoleSocketUrl('conn-1', 'terminal', { resource: 'pod', name: 'my-pod' }, {});

    const parsed = new URL(url);
    expect(parsed.protocol).toBe('wss:');
    expect(parsed.pathname).toBe('/api/integrations/connections/conn-1/console/terminal');
  });

  it('uses ws: and builds the console path and required target params', () => {
    setLocation('http:', 'localhost:9081');

    const url = consoleSocketUrl('conn-42', 'logs', { resource: 'pod', name: 'api-pod' }, {});

    const parsed = new URL(url);
    expect(parsed.protocol).toBe('ws:');
    expect(parsed.host).toBe('localhost:9081');
    expect(parsed.pathname).toBe('/api/integrations/connections/conn-42/console/logs');
    expect(parsed.searchParams.get('resource')).toBe('pod');
    expect(parsed.searchParams.get('name')).toBe('api-pod');
    expect(parsed.searchParams.has('namespace')).toBe(false);
    expect(parsed.searchParams.has('container')).toBe(false);
  });

  it('includes namespace and container when provided', () => {
    setLocation('https:', 'meshery.local');

    const url = consoleSocketUrl(
      'conn-1',
      'terminal',
      {
        resource: 'pod',
        name: 'my-pod',
        namespace: 'meshery',
        container: 'server',
      },
      {},
    );

    const parsed = new URL(url);
    expect(parsed.searchParams.get('namespace')).toBe('meshery');
    expect(parsed.searchParams.get('container')).toBe('server');
  });

  it('omits an empty namespace and container', () => {
    setLocation('https:', 'meshery.local');

    const url = consoleSocketUrl('conn-1', 'terminal', {
      resource: 'pod',
      name: 'my-pod',
      namespace: '',
      container: '',
    });

    const parsed = new URL(url);
    expect(parsed.searchParams.has('namespace')).toBe(false);
    expect(parsed.searchParams.has('container')).toBe(false);
  });

  it('appends command entries in order as repeated query params', () => {
    setLocation('https:', 'meshery.local');

    const url = consoleSocketUrl(
      'conn-1',
      'terminal',
      { resource: 'pod', name: 'my-pod' },
      { command: ['/bin/sh', '-c', 'echo hi', ''] },
    );

    const parsed = new URL(url);
    expect(parsed.searchParams.getAll('command')).toEqual(['/bin/sh', '-c', 'echo hi', '']);
  });

  it('drops undefined, null, and empty string params while keeping false and 0', () => {
    setLocation('https:', 'meshery.local');

    const url = consoleSocketUrl('conn-1', 'logs', { resource: 'pod', name: 'my-pod' }, {
      follow: false,
      tailLines: 0,
      timestamps: true,
      sinceSeconds: undefined,
      previous: null,
      filter: '',
    } as unknown as Parameters<typeof consoleSocketUrl>[3]);

    const parsed = new URL(url);
    expect(parsed.searchParams.get('follow')).toBe('false');
    expect(parsed.searchParams.get('tailLines')).toBe('0');
    expect(parsed.searchParams.get('timestamps')).toBe('true');
    expect(parsed.searchParams.has('sinceSeconds')).toBe(false);
    expect(parsed.searchParams.has('previous')).toBe(false);
    expect(parsed.searchParams.has('filter')).toBe(false);
  });
});

import React from 'react';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { Terminal } from '@xterm/xterm';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ConsoleSocketHandlers } from 'lib/console/consoleSocket';
import ConsolePanel from '../ConsolePanel';
import LogConsole from '../LogConsole';

const getCapabilities = vi.hoisted(() => vi.fn());
vi.mock('@meshery/schemas/mesheryApi', () => ({ useGetConsoleCapabilitiesQuery: getCapabilities }));

const sockets: { url: URL; handlers: ConsoleSocketHandlers }[] = [];
vi.mock('lib/console/consoleSocket', () => ({
  ConsoleSocket: class {
    close = vi.fn();
    constructor(url: string, handlers: ConsoleSocketHandlers) {
      sockets.push({ url: new URL(url), handlers });
    }
  },
}));

// Use xterm's actual buffer and write queue without mounting its browser renderer.
let terminal: Terminal;
let ready: boolean;
const write = (bytes: Uint8Array) => {
  if (ready) terminal.write(bytes);
};
const clear = () => terminal.clear();
vi.mock('../useXTerm', () => ({
  useXTerm: () => ({ ready, write, clear }),
}));

function sendLog(text: string) {
  sockets.at(-1)!.handlers.onData?.(new TextEncoder().encode(text));
}

async function lines() {
  await new Promise<void>((resolve) => terminal.write('', resolve));
  const buffer = terminal.buffer.active;
  return Array.from({ length: buffer.length }, (_, i) =>
    buffer.getLine(i)?.translateToString(true),
  ).filter(Boolean);
}

const workerProps = {
  connectionId: 'cluster',
  target: { resource: 'pod', namespace: 'default', name: 'example', container: 'worker' },
  containers: ['worker', 'sidecar'],
};

function openWorker() {
  return render(<LogConsole {...workerProps} />);
}

describe('Pod log streams', () => {
  beforeEach(() => {
    sockets.length = 0;
    ready = true;
    terminal = new Terminal({ convertEol: true });
  });
  afterEach(() => {
    terminal.dispose();
  });

  it.each(['', '\n'])(
    'starts the selected container on a clean screen (ending %j)',
    async (end) => {
      openWorker();
      sendLog('older worker line\nworker: waiting' + end);
      expect(await lines()).toEqual(['older worker line', 'worker: waiting']);

      fireEvent.mouseDown(screen.getByText('worker'));
      const sidecar = await screen.findByRole('option', { name: 'sidecar' });
      sendLog('pending worker output' + end);
      fireEvent.click(sidecar);
      expect(sockets.at(-1)!.url.searchParams.get('container')).toBe('sidecar');
      sendLog('sidecar: ready\n');
      expect(await lines()).toEqual(['sidecar: ready']);
    },
  );

  it('applies a pending container switch when the terminal becomes ready', async () => {
    ready = false;
    const { rerender } = openWorker();
    fireEvent.mouseDown(screen.getByText('worker'));
    fireEvent.click(await screen.findByRole('option', { name: 'sidecar' }));
    expect(sockets).toHaveLength(0);

    // Queue old bytes at creation, before React observes the ready terminal.
    terminal.write('pending worker output');
    ready = true;
    rerender(<LogConsole {...workerProps} />);
    expect(sockets.map(({ url }) => url.searchParams.get('container'))).toEqual(['sidecar']);
    sendLog('first sidecar line');
    expect(await lines()).toEqual(['first sidecar line']);
  });

  it('uses the resolved container on the first request for a different pod', async () => {
    const { rerender } = openWorker();
    fireEvent.mouseDown(screen.getByText('worker'));
    fireEvent.click(await screen.findByRole('option', { name: 'sidecar' }));
    rerender(<LogConsole {...workerProps} target={{ ...workerProps.target }} />);
    expect(screen.getByRole('combobox', { name: 'Container' })).toHaveTextContent('sidecar');
    sendLog('old sidecar output');

    rerender(
      <LogConsole
        {...workerProps}
        target={{ ...workerProps.target, name: 'api-pod', container: 'api' }}
        containers={['api']}
      />,
    );
    const requests = sockets.filter(({ url }) => url.searchParams.get('name') === 'api-pod');
    expect(requests.map(({ url }) => url.searchParams.get('container'))).toEqual(['api']);
    sendLog('api output');
    expect(await lines()).toEqual(['api output']);
  });

  it('waits for the new pod’s capabilities before opening its log socket', () => {
    const worker = { logs: true, defaultContainer: 'worker', containers: ['worker'] };
    const api = { logs: true, defaultContainer: 'api', containers: ['api'] };
    const panel = (name: string) => (
      <ConsolePanel connectionId="cluster" kind="logs" target={{ resource: 'pod', name }} />
    );
    getCapabilities.mockReturnValue({ data: worker, currentData: worker, isFetching: false });
    const { rerender } = render(panel('worker-pod'));
    getCapabilities.mockReturnValue({ data: worker, currentData: undefined, isFetching: true });
    rerender(panel('api-pod'));
    getCapabilities.mockReturnValue({ data: api, currentData: api, isFetching: false });
    rerender(panel('api-pod'));
    expect(
      sockets.map(({ url }) => [url.searchParams.get('name'), url.searchParams.get('container')]),
    ).toEqual([
      ['worker-pod', 'worker'],
      ['api-pod', 'api'],
    ]);
  });

  it.each([false, true])(
    'keeps the initial tail when paused before attachment (ready=%s)',
    (initialReady) => {
      ready = initialReady;
      const { rerender } = openWorker();
      expect(screen.getAllByText('Opening the log stream…')).toHaveLength(2);
      expect(screen.getByRole('progressbar')).toBeInTheDocument();
      fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
      ready = true;
      rerender(<LogConsole {...workerProps} />);
      expect(screen.getByText('Paused — the upstream stream is closed')).toBeInTheDocument();
      expect(screen.queryByRole('progressbar')).toBeNull();
      fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
      expect(sockets.at(-1)!.url.searchParams.get('tailLines')).toBe('500');
    },
  );

  it.each([
    ['connection', { ...workerProps, connectionId: 'another-cluster' }],
    ['resource', { ...workerProps, target: { ...workerProps.target, resource: 'deployment' } }],
    ['namespace', { ...workerProps, target: { ...workerProps.target, namespace: 'other' } }],
    ['name', { ...workerProps, target: { ...workerProps.target, name: 'another-pod' } }],
  ] as const)('resets output and replays history when the %s changes', async (_field, props) => {
    const { rerender } = openWorker();
    act(() => sockets.at(-1)!.handlers.onReady?.({ terminal: false, logs: true }));
    sendLog('original target');
    fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
    fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
    expect(sockets.at(-1)!.url.searchParams.get('tailLines')).toBe('0');

    rerender(<LogConsole {...props} />);
    expect(sockets.at(-1)!.url.searchParams.get('tailLines')).toBe('500');
    sendLog('new target');
    expect(await lines()).toEqual(['new target']);
  });

  it('preserves the unfinished line when resuming the same stream', async () => {
    openWorker();
    act(() => sockets.at(-1)!.handlers.onReady?.({ terminal: false, logs: true }));
    sendLog('worker: ');
    fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
    fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
    sendLog('ready\n');
    expect(await lines()).toEqual(['worker: ready']);
  });
});

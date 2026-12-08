import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { configureStore } from '@reduxjs/toolkit';
import { Provider } from 'react-redux';
import { mesheryApi } from '@meshery/schemas/mesheryApi';
import { Terminal } from '@xterm/xterm';
import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ConsoleSocketHandlers } from 'lib/console/consoleSocket';
import ConsolePanel from '../ConsolePanel';
import LogConsole from '../LogConsole';

vi.hoisted(() => vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost'));
afterAll(() => {
  vi.unstubAllEnvs();
});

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

function renderPanel(panel: React.ReactElement) {
  const store = configureStore({
    reducer: { [mesheryApi.reducerPath]: mesheryApi.reducer },
    middleware: (defaults) => defaults().concat(mesheryApi.middleware),
  });
  return render(panel, {
    wrapper: ({ children }) => <Provider store={store}>{children}</Provider>,
  });
}

describe('Pod log streams', () => {
  beforeEach(() => {
    sockets.length = 0;
    ready = true;
    terminal = new Terminal({ convertEol: true });
  });
  afterEach(() => {
    terminal.dispose();
    vi.restoreAllMocks();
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

  it('keeps log options while waiting for the new pod’s capabilities', async () => {
    const worker = { logs: true, defaultContainer: 'worker', containers: ['worker'] };
    const api = { logs: true, defaultContainer: 'api', containers: ['api'] };
    const panel = (name: string) => (
      <ConsolePanel connectionId="cluster" kind="logs" target={{ resource: 'pod', name }} />
    );
    const pending = Promise.withResolvers<Response>();
    vi.spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(Response.json(worker))
      .mockReturnValue(pending.promise);
    const { rerender } = renderPanel(panel('worker-pod'));
    await screen.findByRole('combobox', { name: 'Tail' });
    fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Tail' }));
    fireEvent.click(await screen.findByRole('option', { name: '1000 lines' }));
    fireEvent.click(screen.getByTitle('Logs of the previous container instance'));
    rerender(panel('api-pod'));
    expect(screen.getByRole('combobox', { name: 'Tail' })).toHaveTextContent('1000 lines');
    expect(sockets.every(({ url }) => url.searchParams.get('name') === 'worker-pod')).toBe(true);
    pending.resolve(Response.json(api));
    await waitFor(() => expect(sockets.at(-1)!.url.searchParams.get('name')).toBe('api-pod'));
    const requests = sockets.filter(({ url }) => url.searchParams.get('name') === 'api-pod');
    expect(requests.map(({ url }) => Object.fromEntries(url.searchParams))).toEqual([
      expect.objectContaining({ container: 'api', tailLines: '1000', previous: 'true' }),
    ]);
  });

  it('keeps the shell attached across equivalent container targets and switches on a real change', async () => {
    const worker = {
      terminal: true,
      defaultContainer: 'worker',
      containers: ['worker', 'sidecar'],
    };
    const panel = (container?: string) => (
      <ConsolePanel
        connectionId="cluster"
        kind="terminal"
        target={{ resource: 'pod', name: 'worker-pod', container }}
      />
    );
    const fetch = vi
      .spyOn(globalThis, 'fetch')
      .mockImplementation(async () => Response.json(worker));
    const { rerender } = renderPanel(panel());
    await waitFor(() => expect(sockets).toHaveLength(1));
    rerender(panel('worker'));
    rerender(panel());
    expect(sockets).toHaveLength(1);
    expect(fetch).toHaveBeenCalledTimes(1);
    sendLog('shell still attached');
    expect(await lines()).toEqual(['shell still attached']);

    rerender(panel('sidecar'));
    expect(sockets.map(({ url }) => url.searchParams.get('container'))).toEqual([
      'worker',
      'sidecar',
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

  it.each([false, true])(
    'resumes without history after ready and zero bytes (closed=%s)',
    (closed) => {
      openWorker();
      const { handlers } = sockets.at(-1)!;
      act(() => handlers.onReady?.({ terminal: false, logs: true }));
      if (closed) act(() => handlers.onClose?.({ graceful: false, opened: true }));
      fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
      fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
      expect(sockets.at(-1)!.url.searchParams.get('tailLines')).toBe('0');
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

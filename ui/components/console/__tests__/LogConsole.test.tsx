import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { configureStore } from '@reduxjs/toolkit';
import { Provider, useSelector } from 'react-redux';
import { mesheryApi } from '@meshery/schemas/mesheryApi';
import { Terminal } from '@xterm/xterm';
import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ConsoleSocketHandlers } from 'lib/console/consoleSocket';
import type { ConsoleKind } from 'lib/console/protocol';
import ConsolePanel from '../ConsolePanel';
import LogConsole from '../LogConsole';

vi.hoisted(() => vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost'));
afterAll(() => {
  vi.unstubAllEnvs();
});

const sockets: {
  url: URL;
  handlers: ConsoleSocketHandlers;
  close: ReturnType<typeof vi.fn>;
  send: ReturnType<typeof vi.fn>;
}[] = [];
vi.mock('lib/console/consoleSocket', () => ({
  ConsoleSocket: class {
    close = vi.fn();
    send = vi.fn();
    constructor(url: string, handlers: ConsoleSocketHandlers) {
      sockets.push({ url: new URL(url), handlers, close: this.close, send: this.send });
    }
  },
}));

// Use xterm's actual buffer and write queue without mounting its browser renderer.
let terminal: Terminal;
let ready: boolean;
let onShellInput: ((data: string) => void) | undefined;
const write = (bytes: Uint8Array) => {
  if (ready) terminal.write(bytes);
};
const clear = () => terminal.clear();
const fit = vi.fn();
const getGeometry = () => null;
vi.mock('../useXTerm', () => ({
  useXTerm: (options: { onInput?: (data: string) => void }) => {
    onShellInput = options.onInput;
    return { ready, write, clear, fit, getGeometry };
  },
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

const podAddress = { resource: 'pod', namespace: 'default', name: 'example' };
const workerProps = {
  connectionId: 'cluster',
  target: { ...podAddress, container: 'worker' },
  containers: ['worker', 'sidecar'],
};

const workerCapabilities = {
  terminal: true,
  logs: true,
  defaultContainer: 'worker',
  containers: workerProps.containers,
};

function podPanel(kind: ConsoleKind, name: string, container?: string) {
  return (
    <ConsolePanel
      connectionId="cluster"
      kind={kind}
      target={{ resource: 'pod', namespace: 'default', name, container }}
    />
  );
}

function delayCapabilityLookup(initial = workerCapabilities) {
  const pending = Promise.withResolvers<Response>();
  const fetch = vi
    .spyOn(globalThis, 'fetch')
    .mockResolvedValueOnce(Response.json(initial))
    .mockReturnValueOnce(pending.promise)
    .mockImplementation(async () => Response.json(workerCapabilities));
  return { pending, fetch };
}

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

  it('uses the current default for an implicit log stream and subsequent tail changes', async () => {
    const target = { resource: 'pod', namespace: 'default', name: 'example' };
    const { rerender } = render(
      <LogConsole {...workerProps} target={target} defaultContainer="worker" />,
    );
    sendLog('worker output');
    rerender(
      <LogConsole {...workerProps} target={target} containers={['api']} defaultContainer="api" />,
    );
    expect(sockets.at(-1)!.url.searchParams.get('container')).toBe('api');
    sendLog('api output');
    expect(await lines()).toEqual(['api output']);

    fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Tail' }));
    fireEvent.click(await screen.findByRole('option', { name: '1000 lines' }));
    expect(Object.fromEntries(sockets.at(-1)!.url.searchParams)).toMatchObject({
      container: 'api',
      tailLines: '1000',
    });
  });

  it.each([false, true])(
    'pins an address-only log target before opening and resumes after ready (has output=%s)',
    async (hasOutput) => {
      const lookup = Promise.withResolvers<Response>();
      const fetch = vi.spyOn(globalThis, 'fetch').mockReturnValueOnce(lookup.promise);
      render(<LogConsole connectionId="cluster" target={podAddress} />);
      await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
      expect(sockets).toHaveLength(0);
      lookup.resolve(Response.json({ ...workerCapabilities, containers: ['worker'] }));
      await waitFor(() => expect(sockets).toHaveLength(1));
      const [original] = sockets;
      expect(Object.fromEntries(original.url.searchParams)).toMatchObject({
        container: 'worker',
        tailLines: '500',
      });
      act(() => original.handlers.onReady?.(workerCapabilities));
      if (hasOutput) sendLog('worker: ');
      fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
      fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
      expect(sockets).toHaveLength(2);
      expect(Object.fromEntries(sockets[1].url.searchParams)).toMatchObject({
        container: 'worker',
        tailLines: '0',
      });
      sendLog('ready');
      expect(await lines()).toEqual([hasOutput ? 'worker: ready' : 'ready']);
      expect(fetch).toHaveBeenCalledOnce();
    },
  );

  it('keeps an unresolved log socket closed until the user selects a container', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      Response.json({ logs: true, containers: ['worker', 'sidecar'] }),
    );
    render(<LogConsole connectionId="cluster" target={podAddress} />);
    expect(await screen.findByText('Log stream unavailable')).toBeVisible();
    expect(sockets).toHaveLength(0);
    fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Container' }));
    fireEvent.click(await screen.findByRole('option', { name: 'sidecar' }));
    expect(sockets.map(({ url }) => url.searchParams.get('container'))).toEqual(['sidecar']);
  });

  it('resolves standalone logs inside an extension with its own Redux store', async () => {
    const host = configureStore({ reducer: () => ({ label: 'Extension tools' }) });
    const HostToolbar = () => <span>{useSelector((state: { label: string }) => state.label)}</span>;
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(Response.json(workerCapabilities));
    render(
      <Provider store={host}>
        <LogConsole connectionId="cluster" target={podAddress} toolbarEnd={<HostToolbar />} />
      </Provider>,
    );
    await waitFor(() => expect(sockets).toHaveLength(1));
    expect(sockets[0].url.searchParams.get('container')).toBe('worker');
    expect(screen.getByText('Extension tools')).toBeVisible();
  });

  it.each([403, 503])(
    'handles a %i lookup error on a live standalone log stream',
    async (status) => {
      const pending = Promise.withResolvers<Response>();
      vi.spyOn(globalThis, 'fetch').mockReturnValueOnce(pending.promise);
      const { rerender } = openWorker();
      const [original] = sockets;
      act(() => original.handlers.onReady?.(workerCapabilities));
      sendLog('before lookup\n');
      rerender(<LogConsole connectionId="cluster" target={podAddress} />);
      expect(original.close).not.toHaveBeenCalled();
      pending.resolve(Response.json({}, { status }));
      expect(await screen.findByTestId('console-error')).toBeVisible();
      original.handlers.onData?.(new TextEncoder().encode('later frame'));
      expect(sockets).toHaveLength(1);
      if (status === 403) {
        expect(original.close).toHaveBeenCalledOnce();
        expect(screen.queryByRole('button', { name: 'Pause' })).toBeNull();
        expect(await lines()).toEqual(['before lookup']);
      } else {
        expect(original.close).not.toHaveBeenCalled();
        expect(screen.getByRole('button', { name: 'Pause' })).toBeVisible();
        expect(await lines()).toEqual(['before lookup', 'later frame']);
      }
    },
  );

  it.each([true, false])(
    'replaces the displayed tail on reactivation (explicit container=%s)',
    async (explicit) => {
      vi.spyOn(globalThis, 'fetch').mockImplementation(async () =>
        Response.json(workerCapabilities),
      );
      const props = explicit ? workerProps : { connectionId: 'cluster', target: podAddress };
      const { rerender } = render(<LogConsole {...props} />);
      await waitFor(() => expect(sockets).toHaveLength(1));
      sendLog('worker history\n');
      rerender(<LogConsole {...props} active={false} />);
      rerender(<LogConsole {...props} />);
      await waitFor(() => expect(sockets).toHaveLength(2));
      expect(Object.fromEntries(sockets[1].url.searchParams)).toMatchObject({
        container: 'worker',
        tailLines: '500',
      });
      sendLog('worker history\nnew line');
      expect(await lines()).toEqual(['worker history', 'new line']);
    },
  );

  it('pins the only available container for a standalone log stream', async () => {
    render(
      <LogConsole
        {...workerProps}
        target={{ resource: 'pod', namespace: 'default', name: 'example' }}
        containers={['sidecar']}
      />,
    );
    expect(sockets[0].url.searchParams.get('container')).toBe('sidecar');
    act(() => sockets[0].handlers.onReady?.(workerCapabilities));
    sendLog('sidecar: ');
    fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
    fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
    expect(Object.fromEntries(sockets[1].url.searchParams)).toMatchObject({
      container: 'sidecar',
      tailLines: '0',
    });
    sendLog('ready');
    expect(await lines()).toEqual(['sidecar: ready']);
  });

  it('keeps log options while waiting for the new pod’s capabilities', async () => {
    const api = { logs: true, defaultContainer: 'api', containers: ['api'] };
    const { pending } = delayCapabilityLookup();
    const { rerender } = renderPanel(podPanel('logs', 'worker-pod'));
    await screen.findByRole('combobox', { name: 'Tail' });
    fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Tail' }));
    fireEvent.click(await screen.findByRole('option', { name: '1000 lines' }));
    fireEvent.click(screen.getByTitle('Logs of the previous container instance'));
    rerender(podPanel('logs', 'api-pod'));
    expect(screen.getByRole('combobox', { name: 'Tail' })).toHaveTextContent('1000 lines');
    expect(sockets.every(({ url }) => url.searchParams.get('name') === 'worker-pod')).toBe(true);
    pending.resolve(Response.json(api));
    await waitFor(() => expect(sockets.at(-1)!.url.searchParams.get('name')).toBe('api-pod'));
    const requests = sockets.filter(({ url }) => url.searchParams.get('name') === 'api-pod');
    expect(requests.map(({ url }) => Object.fromEntries(url.searchParams))).toEqual([
      expect.objectContaining({ container: 'api', tailLines: '1000', previous: 'true' }),
    ]);
  });

  it.each([
    ['terminal', undefined, 'worker'],
    ['terminal', 'worker', undefined],
    ['logs', undefined, 'worker'],
    ['logs', 'worker', undefined],
  ] as const)(
    'keeps the live %s socket when %s and %s resolve to the same container',
    async (kind, from, to) => {
      const { pending, fetch } = delayCapabilityLookup({
        ...workerCapabilities,
        defaultContainer: from ? 'sidecar' : 'worker',
      });
      const { rerender } = renderPanel(podPanel(kind, 'worker-pod', from));
      await screen.findByRole('combobox', { name: 'Container' });
      const [original] = sockets;
      rerender(podPanel(kind, 'worker-pod', to));
      await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
      expect(new URL((fetch.mock.lastCall![0] as Request).url).searchParams.get('container')).toBe(
        to ?? null,
      );
      expect(sockets).toHaveLength(1);
      expect(original.close).not.toHaveBeenCalled();
      sendLog('still attached');
      expect(await lines()).toEqual(['still attached']);
      pending.resolve(Response.json(workerCapabilities));
      await screen.findByRole('combobox', { name: 'Container' });
      expect(sockets).toHaveLength(1);
      expect(original.close).not.toHaveBeenCalled();

      rerender(podPanel(kind, 'worker-pod', 'sidecar'));
      await waitFor(() =>
        expect(sockets.map(({ url }) => url.searchParams.get('container'))).toEqual([
          'worker',
          'sidecar',
        ]),
      );
    },
  );

  it.each(['worker', 'sidecar'])(
    'resolves a paused implicit log request to %s before changing its buffer',
    async (confirmed) => {
      const { pending } = delayCapabilityLookup({
        ...workerCapabilities,
        defaultContainer: 'sidecar',
      });
      const { rerender } = renderPanel(podPanel('logs', 'worker-pod', 'worker'));
      await screen.findByRole('combobox', { name: 'Container' });
      act(() => sockets[0].handlers.onReady?.(workerCapabilities));
      sendLog('worker history');
      fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
      rerender(podPanel('logs', 'worker-pod'));
      expect(await lines()).toEqual(['worker history']);
      pending.resolve(Response.json({ ...workerCapabilities, defaultContainer: confirmed }));
      expect(await screen.findByRole('combobox', { name: 'Container' })).toHaveTextContent(
        confirmed,
      );
      expect(await lines()).toEqual(confirmed === 'worker' ? ['worker history'] : []);
      fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
      expect(Object.fromEntries(sockets.at(-1)!.url.searchParams)).toMatchObject({
        container: confirmed,
        tailLines: confirmed === 'worker' ? '0' : '500',
      });
    },
  );

  it('waits for the newly implicit target before replacing a pinned shell', async () => {
    const { pending } = delayCapabilityLookup();
    const { rerender } = renderPanel(podPanel('terminal', 'worker-pod', 'worker'));
    await screen.findByRole('combobox', { name: 'Container' });
    rerender(podPanel('terminal', 'worker-pod'));
    expect(sockets).toHaveLength(1);
    expect(sockets[0].close).not.toHaveBeenCalled();
    pending.resolve(Response.json({ ...workerCapabilities, defaultContainer: 'sidecar' }));
    expect(await screen.findByRole('combobox', { name: 'Container' })).toHaveTextContent('sidecar');
    expect(sockets.map(({ url }) => url.searchParams.get('container'))).toEqual([
      'worker',
      'sidecar',
    ]);
    expect(sockets[0].close).toHaveBeenCalledOnce();
  });

  it.each([
    ['terminal', 'cached'],
    ['logs', 'cached'],
    ['terminal', 'pending'],
    ['logs', 'pending'],
  ] as const)(
    'revalidates the %s default when its prior implicit lookup is %s',
    async (kind, prior) => {
      const first = Promise.withResolvers<Response>();
      const pending = Promise.withResolvers<Response>();
      const stale = { ...workerCapabilities, defaultContainer: 'sidecar' };
      const fetch = vi
        .spyOn(globalThis, 'fetch')
        .mockReturnValueOnce(first.promise)
        .mockResolvedValueOnce(Response.json(workerCapabilities))
        .mockReturnValueOnce(pending.promise);
      const { rerender } = renderPanel(podPanel(kind, 'worker-pod'));
      await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
      if (prior === 'cached') {
        first.resolve(Response.json(stale));
        expect(await screen.findByRole('combobox', { name: 'Container' })).toHaveTextContent(
          'sidecar',
        );
      }
      rerender(podPanel(kind, 'worker-pod', 'worker'));
      expect(await screen.findByRole('combobox', { name: 'Container' })).toHaveTextContent(
        'worker',
      );
      const worker = sockets.at(-1)!;
      expect(worker.url.searchParams.get('container')).toBe('worker');
      act(() => worker.handlers.onReady?.(workerCapabilities));
      if (kind === 'logs') {
        sendLog('worker history');
        fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
      }

      rerender(podPanel(kind, 'worker-pod'));
      await waitFor(() => expect(fetch).toHaveBeenCalledTimes(3));
      const request = new URL((fetch.mock.lastCall![0] as Request).url);
      expect(request.pathname).toBe('/api/integrations/connections/cluster/console/capabilities');
      expect(Object.fromEntries(request.searchParams)).toEqual({
        resource: 'pod',
        name: 'worker-pod',
        namespace: 'default',
      });
      if (prior === 'pending') await act(async () => first.resolve(Response.json(stale)));
      expect(sockets.at(-1)).toBe(worker);
      if (kind === 'logs') expect(await lines()).toEqual(['worker history']);
      pending.resolve(Response.json(workerCapabilities));
      expect(await screen.findByRole('combobox', { name: 'Container' })).toHaveTextContent(
        'worker',
      );
      expect(sockets.at(-1)).toBe(worker);
      if (kind === 'terminal') {
        expect(worker.close).not.toHaveBeenCalled();
        onShellInput!('pwd\n');
        expect(worker.send).toHaveBeenCalledWith(new TextEncoder().encode('pwd\n'));
      } else {
        fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
        expect(Object.fromEntries(sockets.at(-1)!.url.searchParams)).toMatchObject({
          container: 'worker',
          tailLines: '0',
        });
        expect(await lines()).toEqual(['worker history']);
      }
    },
  );

  it('shows the lookup error without opening a shell on a failed first lookup', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(Response.json({}, { status: 503 }));
    renderPanel(podPanel('terminal', 'worker-pod'));
    expect(await screen.findByTestId('console-error')).toBeInTheDocument();
    expect(sockets).toHaveLength(0);
  });

  it.each(['terminal', 'logs'] as const)(
    'keeps the live %s pane after a transient capability error',
    async (kind) => {
      const { pending } = delayCapabilityLookup();
      const { rerender } = renderPanel(podPanel(kind, 'worker-pod'));
      await screen.findByRole('combobox', { name: 'Container' });
      if (kind === 'logs') {
        fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Tail' }));
        fireEvent.click(await screen.findByRole('option', { name: '1000 lines' }));
      }
      const original = sockets.at(-1)!;
      act(() => original.handlers.onReady?.(workerCapabilities));
      sendLog('before lookup\n');
      rerender(podPanel(kind, 'worker-pod', 'worker'));
      pending.resolve(Response.json({}, { status: 503 }));
      expect(await screen.findByTestId('console-error')).toBeInTheDocument();
      expect(sockets.at(-1)).toBe(original);
      expect(original.close).not.toHaveBeenCalled();
      sendLog('after failure');
      expect(await lines()).toEqual(['before lookup', 'after failure']);
      if (kind === 'terminal') {
        onShellInput!('pwd\n');
        expect(original.send).toHaveBeenCalledWith(new TextEncoder().encode('pwd\n'));
      } else {
        expect(screen.getByRole('combobox', { name: 'Tail' })).toHaveTextContent('1000 lines');
        fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
        fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
        expect(sockets.at(-1)).toBe(original);
        expect(original.close).toHaveBeenCalledOnce();
        expect(screen.getByTestId('console-error')).toBeVisible();
        expect(screen.getByText('Log stream unavailable')).toBeVisible();
        expect(screen.queryByRole('progressbar')).toBeNull();
        expect(screen.queryAllByText('Opening the log stream…')).toHaveLength(0);
      }
    },
  );

  it.each(['terminal', 'logs'] as const)(
    'honors an explicit host container after a manual %s selection',
    async (kind) => {
      const { pending } = delayCapabilityLookup();
      const { rerender } = renderPanel(podPanel(kind, 'worker-pod'));
      fireEvent.mouseDown(await screen.findByRole('combobox', { name: 'Container' }));
      fireEvent.click(await screen.findByRole('option', { name: 'sidecar' }));
      const sidecar = sockets.at(-1)!;
      expect(sidecar.url.searchParams.get('container')).toBe('sidecar');
      rerender(podPanel(kind, 'worker-pod', 'worker'));
      expect(sidecar.close).toHaveBeenCalledTimes(1);
      const live = sockets.filter(({ close }) => close.mock.calls.length === 0);
      expect(live.map(({ url }) => url.searchParams.get('container'))).toEqual(
        kind === 'terminal' ? ['worker'] : [],
      );
      if (kind === 'terminal') {
        onShellInput!('pwd\n');
        expect(live[0].send).toHaveBeenCalledWith(new TextEncoder().encode('pwd\n'));
        expect(sidecar.send).not.toHaveBeenCalled();
      }

      pending.resolve(Response.json(workerCapabilities));
      expect(await screen.findByRole('combobox', { name: 'Container' })).toHaveTextContent(
        'worker',
      );
      expect(sockets.map(({ url }) => url.searchParams.get('container'))).toEqual([
        'worker',
        'sidecar',
        'worker',
      ]);
    },
  );

  it('refreshes shell eligibility for an explicit container after viewing logs', async () => {
    const fetch = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(Response.json({ ...workerCapabilities, terminal: false }))
      .mockResolvedValueOnce(Response.json(workerCapabilities));
    const { rerender } = renderPanel(podPanel('logs', 'example'));
    await screen.findByRole('combobox', { name: 'Tail' });
    rerender(podPanel('terminal', 'example', 'sidecar'));
    expect(await screen.findByRole('combobox', { name: 'Container' })).toHaveTextContent('sidecar');
    expect(new URL((fetch.mock.lastCall![0] as Request).url).searchParams.get('container')).toBe(
      'sidecar',
    );
    expect(sockets.at(-1)!.url.pathname).toMatch(/\/console\/terminal$/);
    expect(sockets.at(-1)!.url.searchParams.get('container')).toBe('sidecar');
  });

  it.each(['terminal', 'logs'] as const)(
    'keeps the live %s while rechecking a previously unsupported explicit target',
    async (kind) => {
      const other = kind === 'terminal' ? 'logs' : 'terminal';
      const pending = Promise.withResolvers<Response>();
      const fetch = vi
        .spyOn(globalThis, 'fetch')
        .mockResolvedValueOnce(Response.json({ ...workerCapabilities, [kind]: false }))
        .mockResolvedValueOnce(Response.json(workerCapabilities))
        .mockReturnValueOnce(pending.promise);
      const { rerender } = renderPanel(podPanel(other, 'example', 'worker'));
      await screen.findByRole('combobox', { name: 'Container' });
      rerender(podPanel(other, 'example'));
      await screen.findByRole('combobox', { name: 'Container' });
      rerender(podPanel(kind, 'example'));
      const live = sockets.at(-1)!;
      expect(live.url.pathname).toBe(`/api/integrations/connections/cluster/console/${kind}`);
      expect(live.url.searchParams.get('container')).toBe('worker');
      act(() => live.handlers.onReady?.(workerCapabilities));
      rerender(podPanel(kind, 'example', 'worker'));
      await waitFor(() => expect(fetch).toHaveBeenCalledTimes(3));
      const request = new URL((fetch.mock.lastCall![0] as Request).url);
      expect(Object.fromEntries(request.searchParams)).toEqual({
        resource: 'pod',
        name: 'example',
        namespace: 'default',
        container: 'worker',
      });
      expect(live.close).not.toHaveBeenCalled();
      pending.resolve(Response.json(workerCapabilities));
      await screen.findByRole('combobox', { name: 'Container' });
      expect(sockets.at(-1)).toBe(live);
      expect(live.close).not.toHaveBeenCalled();
      sendLog('still attached');
      expect(await lines()).toEqual(['still attached']);
    },
  );

  it.each([
    ['api', 'worker', true],
    [undefined, 'api', true],
    [undefined, 'api', false],
    [undefined, 'worker', true],
    [undefined, 'worker', false],
    [undefined, undefined, false],
  ] as const)(
    'retargets a live shell (URL container=%s, ready default=%s, HTTP resolved=%s)',
    async (container, announced, httpFirst) => {
      const httpCaps = {
        ...workerCapabilities,
        defaultContainer: 'api',
        containers: ['worker', 'api'],
      };
      const { pending, fetch } = delayCapabilityLookup();
      fetch.mockImplementation(async () => Response.json(httpCaps));
      const { rerender } = renderPanel(podPanel('terminal', 'worker-pod', 'worker'));
      await screen.findByRole('combobox', { name: 'Container' });
      const [original] = sockets;
      act(() => original.handlers.onReady?.(httpCaps));
      expect(screen.getByText('Attached to worker')).toBeInTheDocument();

      rerender(podPanel('terminal', 'api-pod', container));
      expect(original.close).toHaveBeenCalledOnce();
      const live = sockets.filter(({ close }) => close.mock.calls.length === 0);
      expect(
        live.map(({ url }) => [url.searchParams.get('name'), url.searchParams.get('container')]),
      ).toEqual([['api-pod', container ?? null]]);
      const [shell] = live;
      act(() => original.handlers.onReady?.(httpCaps));
      expect(screen.getByText('Opening a shell…')).toBeInTheDocument();
      expect(screen.queryByText('Exited')).toBeNull();
      const attachmentLabel = container
        ? `Attached to ${container}`
        : 'Attached (container unconfirmed)';
      if (announced) {
        act(() => shell.handlers.onReady?.({ ...httpCaps, defaultContainer: announced }));
        expect(screen.getByText(attachmentLabel)).toBeInTheDocument();
      }
      if (httpFirst) {
        pending.resolve(Response.json(httpCaps));
        expect(await screen.findByRole('combobox', { name: 'Container' })).toHaveTextContent(
          container ?? 'Container',
        );
        expect(screen.getByText(attachmentLabel)).toBeInTheDocument();
        expect(shell.close).not.toHaveBeenCalled();
      }

      rerender(podPanel('terminal', 'api-pod', 'api'));
      const destination = sockets.at(-1)!;
      if (container === 'api') {
        expect(destination).toBe(shell);
        expect(shell.close).not.toHaveBeenCalled();
      } else {
        expect(shell.close).toHaveBeenCalledOnce();
        expect(destination.url.searchParams.get('container')).toBe('api');
        act(() => destination.handlers.onReady?.({ ...httpCaps, defaultContainer: 'worker' }));
      }
      onShellInput!('pwd\n');
      expect(destination.send).toHaveBeenCalledWith(new TextEncoder().encode('pwd\n'));
      expect(await screen.findByRole('combobox', { name: 'Container' })).toHaveTextContent('api');
      expect(screen.getByText('Attached to api')).toBeInTheDocument();
      if (!httpFirst) pending.resolve(Response.json(httpCaps));
    },
  );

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

  it('resumes without history when Pause lands in the same turn as ready', () => {
    openWorker();
    const pause = screen.getByRole('button', { name: 'Pause' });
    act(() => {
      sockets[0]!.handlers.onReady?.(workerCapabilities);
      fireEvent.click(pause);
    });
    fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
    expect(sockets.at(-1)!.url.searchParams.get('tailLines')).toBe('0');
  });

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
    const { url } = sockets.at(-1)!;
    expect(url.pathname).toBe(`/api/integrations/connections/${props.connectionId}/console/logs`);
    expect(Object.fromEntries(url.searchParams)).toMatchObject({
      resource: props.target.resource,
      namespace: props.target.namespace,
      name: props.target.name,
      container: props.target.container,
      tailLines: '500',
    });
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

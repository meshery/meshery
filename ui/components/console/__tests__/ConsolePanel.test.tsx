import { lines, onShellInput, sendLog, sockets, workerCapabilities } from './consoleTestHarness';
import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { configureStore } from '@reduxjs/toolkit';
import { Provider } from 'react-redux';
import { mesheryApi } from '@meshery/schemas/mesheryApi';
import { describe, expect, it, vi } from 'vitest';
import type { ConsoleKind } from 'lib/console/protocol';
import ConsolePanel from '../ConsolePanel';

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

function renderPanel(panel: React.ReactElement) {
  const store = configureStore({
    reducer: { [mesheryApi.reducerPath]: mesheryApi.reducer },
    middleware: (defaults) => defaults().concat(mesheryApi.middleware),
  });
  return render(panel, {
    wrapper: ({ children }) => <Provider store={store}>{children}</Provider>,
  });
}

describe('Console panel retargeting', () => {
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
      const { pending, fetch } = delayCapabilityLookup();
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
        const retry = Promise.withResolvers<Response>();
        fetch.mockReturnValueOnce(retry.promise);
        fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
        const follow = screen.getByTitle('Follow the stream');
        fireEvent.click(follow);
        expect(screen.getByRole('button', { name: 'Resume' })).toBeDisabled();
        fireEvent.click(follow);
        expect(screen.getByRole('button', { name: 'Resume' })).toBeEnabled();
        expect(fetch).toHaveBeenCalledTimes(2);
        expect(await lines()).toEqual(['before lookup', 'after failure']);
        fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
        await waitFor(() => expect(fetch).toHaveBeenCalledTimes(3));
        expect(sockets.at(-1)).toBe(original);
        expect(original.close).toHaveBeenCalledOnce();

        retry.resolve(Response.json({}, { status: 503 }));
        expect(await screen.findByText('Log stream unavailable')).toBeVisible();
        expect(screen.getByTestId('console-error')).toBeVisible();
        expect(screen.queryByRole('progressbar')).toBeNull();
        expect(screen.queryAllByText('Opening the log stream…')).toHaveLength(0);
        fireEvent.click(follow);
        expect(screen.getByRole('button', { name: 'Resume' })).toBeDisabled();
        fireEvent.click(follow);
        expect(screen.getByRole('button', { name: 'Resume' })).toBeEnabled();
        expect(fetch).toHaveBeenCalledTimes(3);
        expect(sockets.at(-1)).toBe(original);
        fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
        await waitFor(() => expect(sockets.at(-1)).not.toBe(original));
        expect(fetch).toHaveBeenCalledTimes(4);
        expect(Object.fromEntries(sockets.at(-1)!.url.searchParams)).toMatchObject({
          name: 'worker-pod',
          container: 'worker',
          tailLines: '0',
        });
        sendLog(' and recovery');
        expect(await lines()).toEqual(['before lookup', 'after failure and recovery']);
      }
    },
  );

  it('retries a blocked lookup after changing Tail before Pause', async () => {
    const { pending, fetch } = delayCapabilityLookup();
    const { rerender } = renderPanel(podPanel('logs', 'worker-pod'));
    await screen.findByRole('combobox', { name: 'Container' });
    const [original] = sockets;
    act(() => original.handlers.onReady?.(workerCapabilities));
    sendLog('old tail');
    rerender(podPanel('logs', 'worker-pod', 'worker'));
    pending.resolve(Response.json({}, { status: 503 }));
    await screen.findByTestId('console-error');
    expect(original.close).not.toHaveBeenCalled();

    fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Tail' }));
    fireEvent.click(await screen.findByRole('option', { name: '1000 lines' }));
    expect(original.close).toHaveBeenCalledOnce();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled();
    fireEvent.click(screen.getByTitle('Follow the stream'));
    expect(fetch).toHaveBeenCalledTimes(2);
    expect(sockets).toHaveLength(1);

    const retry = Promise.withResolvers<Response>();
    fetch.mockReturnValueOnce(retry.promise);
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(3));
    expect(sockets).toHaveLength(1);
    retry.resolve(Response.json(workerCapabilities));
    await waitFor(() => expect(sockets).toHaveLength(2));
    expect(Object.fromEntries(sockets[1].url.searchParams)).toMatchObject({
      container: 'worker',
      follow: 'false',
      tailLines: '1000',
    });
    sendLog('new tail');
    expect(await lines()).toEqual(['new tail']);
  });

  it('loads one fresh tail if Follow is turned off while the paused target is being confirmed', async () => {
    const { pending, fetch } = delayCapabilityLookup();
    const { rerender } = renderPanel(podPanel('logs', 'worker-pod'));
    await screen.findByRole('combobox', { name: 'Container' });
    const [original] = sockets;
    act(() => original.handlers.onReady?.(workerCapabilities));
    sendLog('old worker output');
    fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
    rerender(podPanel('logs', 'worker-pod', 'worker'));
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
    fireEvent.click(screen.getByTitle('Follow the stream'));
    expect(original.close).toHaveBeenCalledOnce();
    expect(sockets).toHaveLength(1);
    expect(await lines()).toEqual(['old worker output']);

    pending.resolve(Response.json(workerCapabilities));
    await waitFor(() => expect(sockets).toHaveLength(2));
    expect(Object.fromEntries(sockets[1].url.searchParams)).toMatchObject({
      container: 'worker',
      follow: 'false',
      tailLines: '500',
    });
    sendLog('one-time tail');
    expect(await lines()).toEqual(['one-time tail']);
  });

  it.each([{ logs: true }, { logs: true, containers: [] }])(
    'closes the pinned stream and explains the empty container list for %j',
    async (capabilities) => {
      const { pending } = delayCapabilityLookup();
      const { rerender } = renderPanel(podPanel('logs', 'worker-pod'));
      await screen.findByRole('combobox', { name: 'Container' });
      const [original] = sockets;
      rerender(podPanel('logs', 'worker-pod', 'worker'));
      pending.resolve(Response.json(capabilities));

      expect(
        await screen.findByText(
          'No containers are available for logs. Check the workload’s container list.',
        ),
      ).toBeVisible();
      expect(original.close).toHaveBeenCalledOnce();
      fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
      fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
      expect(sockets).toHaveLength(1);
      expect(screen.queryByRole('combobox', { name: 'Container' })).toBeNull();
    },
  );

  it('waits for a valid selection when Resume finds the pinned container gone', async () => {
    const { pending, fetch } = delayCapabilityLookup();
    const { rerender } = renderPanel(podPanel('logs', 'worker-pod'));
    await screen.findByRole('combobox', { name: 'Container' });
    act(() => sockets[0].handlers.onReady?.(workerCapabilities));
    sendLog('worker history');
    rerender(podPanel('logs', 'worker-pod', 'worker'));
    pending.resolve(Response.json({}, { status: 503 }));
    await screen.findByTestId('console-error');
    fetch.mockResolvedValueOnce(Response.json({ logs: true, containers: ['api'] }));
    fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
    fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
    fireEvent.mouseDown(await screen.findByRole('combobox', { name: 'Container' }));
    const api = await screen.findByRole('option', { name: 'api' });
    expect(sockets).toHaveLength(1);
    fireEvent.click(api);
    await waitFor(() => expect(sockets).toHaveLength(2));
    expect(Object.fromEntries(sockets[1].url.searchParams)).toMatchObject({
      container: 'api',
      tailLines: '500',
    });
    sendLog('api history');
    expect(await lines()).toEqual(['api history']);
  });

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
});

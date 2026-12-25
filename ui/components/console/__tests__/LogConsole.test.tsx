import {
  lines,
  podAddress,
  sendLog,
  setTerminalReady,
  sockets,
  terminal,
  workerCapabilities,
  workerProps,
} from './consoleTestHarness';
import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { configureStore } from '@reduxjs/toolkit';
import { Provider, useSelector } from 'react-redux';
import { describe, expect, it, vi } from 'vitest';
import LogConsole from '../LogConsole';

function openWorker() {
  return render(<LogConsole {...workerProps} />);
}

describe('Pod log streams', () => {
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
    setTerminalReady(false);
    const { rerender } = openWorker();
    fireEvent.mouseDown(screen.getByText('worker'));
    fireEvent.click(await screen.findByRole('option', { name: 'sidecar' }));
    expect(sockets).toHaveLength(0);

    // Queue old bytes at creation, before React observes the ready terminal.
    terminal.write('pending worker output');
    setTerminalReady(true);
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
      lookup.resolve(Response.json({ logs: true, defaultContainer: 'worker' }));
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

  it('clears host container choices when the lookup confirms none', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(Response.json({ logs: true }));
    render(<LogConsole {...workerProps} target={podAddress} />);
    expect(await screen.findByText(/No containers are available for logs/)).toBeVisible();
    expect(screen.queryByRole('combobox', { name: 'Container' })).toBeNull();
    expect(sockets).toHaveLength(0);
  });

  it('preserves log options across a deployment that no longer supports logs', async () => {
    const target = { ...podAddress, resource: 'deployment' };
    const reason = "The deployment 'example' has no pods to attach to.";
    const pending = Promise.withResolvers<Response>();
    vi.spyOn(globalThis, 'fetch').mockReturnValueOnce(pending.promise);
    const { rerender } = render(
      <LogConsole {...workerProps} target={{ ...target, container: 'worker' }} />,
    );
    fireEvent.click(screen.getByTitle('Follow the stream'));
    fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Tail' }));
    fireEvent.click(await screen.findByRole('option', { name: '1000 lines' }));
    const original = sockets.at(-1)!;
    const streamCount = sockets.length;
    act(() => original.handlers.onReady?.(workerCapabilities));
    rerender(<LogConsole connectionId="cluster" target={target} toolbarEnd="Extension tools" />);
    expect(original.close).not.toHaveBeenCalled();

    pending.resolve(Response.json({ logs: false, reason }));
    expect(await screen.findByText(reason)).toBeVisible();
    expect(screen.queryByText(/No containers are available for logs/)).toBeNull();
    expect(screen.getByText('Extension tools')).toBeVisible();
    expect(original.close).toHaveBeenCalledOnce();
    expect(sockets).toHaveLength(streamCount);

    rerender(<LogConsole {...workerProps} />);
    expect(sockets).toHaveLength(streamCount + 1);
    expect(Object.fromEntries(sockets.at(-1)!.url.searchParams)).toMatchObject({
      resource: 'pod',
      follow: 'false',
      tailLines: '1000',
    });
  });

  it('does not offer Resume after the first capability lookup fails', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(Response.json({}, { status: 503 }));
    render(<LogConsole connectionId="cluster" target={podAddress} />);
    expect(await screen.findByTestId('console-error')).toBeVisible();
    expect(screen.getByText('Log stream unavailable')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled();
    expect(screen.queryByRole('button', { name: 'Resume' })).toBeNull();
    expect(sockets).toHaveLength(0);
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
      const fetch = vi.spyOn(globalThis, 'fetch').mockReturnValueOnce(pending.promise);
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
        const retry = Promise.withResolvers<Response>();
        fetch.mockReturnValueOnce(retry.promise);
        fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
        fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
        await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
        expect(sockets).toHaveLength(1);
        retry.resolve(Response.json({ logs: true, defaultContainer: 'api', containers: ['api'] }));
        await waitFor(() => expect(sockets).toHaveLength(2));
        expect(Object.fromEntries(sockets[1].url.searchParams)).toMatchObject({
          container: 'api',
          tailLines: '500',
        });
        sendLog('api history');
        expect(await lines()).toEqual(['api history']);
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

  it.each([false, true])(
    'keeps the initial tail when paused before attachment (ready=%s)',
    (initialReady) => {
      setTerminalReady(initialReady);
      const { rerender } = openWorker();
      expect(screen.getAllByText('Opening the log stream…')).toHaveLength(2);
      expect(screen.getByRole('progressbar')).toBeInTheDocument();
      fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
      setTerminalReady(true);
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

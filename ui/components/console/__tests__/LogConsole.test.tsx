import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { Terminal } from '@xterm/xterm';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useConsoleSocket } from 'lib/console/useConsoleSocket';
import LogConsole from '../LogConsole';

vi.mock('lib/console/useConsoleSocket', () => ({
  useConsoleSocket: vi.fn(() => ({ status: 'open', closed: null })),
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
  const socket = vi.mocked(useConsoleSocket).mock.lastCall?.[0];
  expect(socket?.url).toBeTruthy();
  socket?.onData?.(new TextEncoder().encode(text));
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
      expect(vi.mocked(useConsoleSocket).mock.lastCall?.[0].url).toContain('container=sidecar');
      sendLog('sidecar: ready\n');
      expect(await lines()).toEqual(['sidecar: ready']);
    },
  );

  it('applies a pending container switch when the terminal becomes ready', async () => {
    ready = false;
    const { rerender } = openWorker();
    fireEvent.mouseDown(screen.getByText('worker'));
    fireEvent.click(await screen.findByRole('option', { name: 'sidecar' }));
    expect(vi.mocked(useConsoleSocket).mock.lastCall?.[0].enabled).toBe(false);

    // Queue old bytes at creation, before React observes the ready terminal.
    terminal.write('pending worker output');
    ready = true;
    rerender(<LogConsole {...workerProps} />);
    const socket = vi.mocked(useConsoleSocket).mock.lastCall?.[0];
    expect(socket?.enabled).toBe(true);
    expect(socket?.url).toContain('container=sidecar');
    sendLog('first sidecar line');
    expect(await lines()).toEqual(['first sidecar line']);
  });

  it.each([
    ['connection', { ...workerProps, connectionId: 'another-cluster' }],
    ['resource', { ...workerProps, target: { ...workerProps.target, resource: 'deployment' } }],
    ['namespace', { ...workerProps, target: { ...workerProps.target, namespace: 'other' } }],
    ['name', { ...workerProps, target: { ...workerProps.target, name: 'another-pod' } }],
  ] as const)('resets output and replays history when the %s changes', async (_field, props) => {
    const { rerender } = openWorker();
    sendLog('original target');
    fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
    fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
    expect(vi.mocked(useConsoleSocket).mock.lastCall?.[0].url).toContain('tailLines=0');

    rerender(<LogConsole {...props} />);
    expect(vi.mocked(useConsoleSocket).mock.lastCall?.[0].url).toContain('tailLines=500');
    sendLog('new target');
    expect(await lines()).toEqual(['new target']);
  });

  it('preserves the unfinished line when resuming the same stream', async () => {
    openWorker();
    sendLog('worker: ');
    fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
    fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
    sendLog('ready\n');
    expect(await lines()).toEqual(['worker: ready']);
  });
});

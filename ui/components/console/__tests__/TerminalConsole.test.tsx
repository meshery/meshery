import {
  lines,
  onShellInput,
  sendLog as sendOutput,
  setTerminalReady,
  sockets,
  terminal,
  workerCapabilities,
  workerProps,
} from './consoleTestHarness';
import React from 'react';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import TerminalConsole from '../TerminalConsole';

async function switchContainer(from: string, to: string) {
  // Only the select itself: a menu that is still closing shows the same name.
  fireEvent.mouseDown(screen.getByText(from, { selector: '[role="combobox"]' }));
  fireEvent.click(await screen.findByRole('option', { name: to }));
}
const switchToSidecar = () => switchContainer('worker', 'sidecar');

describe('Pod terminal', () => {
  it('starts the shell of another container on a clean screen', async () => {
    render(<TerminalConsole {...workerProps} />);
    sendOutput('worker# ls\r\nbin\r\nworker#');
    expect(await lines()).toEqual(['worker# ls', 'bin', 'worker#']);

    await switchToSidecar();
    expect(sockets.at(-1)!.url.searchParams.get('container')).toBe('sidecar');
    sendOutput('sidecar#');
    expect(await lines()).toEqual(['sidecar#']);

    onShellInput!('ls');
    expect(sockets.at(-1)!.send).toHaveBeenCalledExactlyOnceWith(new TextEncoder().encode('ls'));
  });

  it('shows only the newest shell after a quick switch back to the first container', async () => {
    render(<TerminalConsole {...workerProps} />);
    sendOutput('worker# ls\r\nbin\r\nworker#');

    await switchToSidecar();
    await switchContainer('sidecar', 'worker');
    expect(sockets.map(({ url }) => url.searchParams.get('container'))).toEqual([
      'worker',
      'sidecar',
      'worker',
    ]);

    // Output still in flight from the shells that the switches closed.
    const [firstWorker, sidecar] = sockets;
    firstWorker.handlers.onData!(new TextEncoder().encode('old worker output\r\n'));
    sidecar.handlers.onData!(new TextEncoder().encode('sidecar#\r\n'));
    sendOutput('worker#');
    expect(await lines()).toEqual(['worker#']);
  });

  it('leaves the full-screen program of the previous container', async () => {
    render(<TerminalConsole {...workerProps} />);
    sendOutput('\x1b[?1049h\x1b[Htop - 10:00 up 1 day');
    expect(await lines()).toEqual(['top - 10:00 up 1 day']);
    expect(terminal.buffer.active.type).toBe('alternate');

    await switchToSidecar();
    sendOutput('sidecar#');
    expect(await lines()).toEqual(['sidecar#']);
    expect(terminal.buffer.active.type).toBe('normal');
  });

  it('opens the shell once the terminal can show its first output', async () => {
    setTerminalReady(false);
    const { rerender } = render(<TerminalConsole {...workerProps} />);
    expect(sockets).toHaveLength(0);
    expect(screen.getByText('Connecting…')).toBeVisible();
    expect(screen.getByText('Opening a shell…')).toBeVisible();

    setTerminalReady(true);
    rerender(<TerminalConsole {...workerProps} />);
    expect(sockets).toHaveLength(1);
    act(() => sockets.at(-1)!.handlers.onReady?.(workerCapabilities));
    sendOutput('worker#');
    expect(await lines()).toEqual(['worker#']);
    expect(screen.getByText('Attached to worker')).toBeVisible();
    expect(screen.queryByText('Opening a shell…')).toBeNull();
  });

  it('sends the terminal size once the shell attaches', () => {
    setTerminalReady(false);
    const { rerender } = render(<TerminalConsole {...workerProps} />);
    terminal.resize(132, 40);
    setTerminalReady(true);
    rerender(<TerminalConsole {...workerProps} />);

    // A size sent before the shell attaches is lost.
    const { handlers, resize } = sockets.at(-1)!;
    expect(resize).not.toHaveBeenCalled();
    act(() => handlers.onReady?.(workerCapabilities));
    expect(resize).toHaveBeenCalledExactlyOnceWith(132, 40);
  });

  it('keeps the shell and its output when the parent renders again', async () => {
    const { rerender } = render(<TerminalConsole {...workerProps} />);
    sendOutput('worker#');
    rerender(<TerminalConsole {...workerProps} target={{ ...workerProps.target }} />);
    expect(sockets).toHaveLength(1);
    expect(await lines()).toEqual(['worker#']);
  });
});

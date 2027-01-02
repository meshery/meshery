import { Terminal } from '@xterm/xterm';
import { afterAll, afterEach, beforeEach, vi } from 'vitest';
import type { ConsoleSocketHandlers } from 'lib/console/consoleSocket';

vi.hoisted(() => vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost'));
afterAll(() => {
  vi.unstubAllEnvs();
});

export const sockets: {
  url: URL;
  handlers: ConsoleSocketHandlers;
  close: ReturnType<typeof vi.fn>;
  send: ReturnType<typeof vi.fn>;
  resize: ReturnType<typeof vi.fn>;
}[] = [];
vi.mock('lib/console/consoleSocket', () => ({
  ConsoleSocket: class {
    close = vi.fn();
    send = vi.fn();
    resize = vi.fn();
    constructor(url: string, handlers: ConsoleSocketHandlers) {
      sockets.push({
        url: new URL(url),
        handlers,
        close: this.close,
        send: this.send,
        resize: this.resize,
      });
    }
  },
}));

// Use xterm's actual buffer and write queue without mounting its browser renderer.
export let terminal: Terminal;
let ready: boolean;
export let onShellInput: ((data: string) => void) | undefined;
const write = (bytes: Uint8Array) => {
  if (ready) terminal.write(bytes);
};
const clear = () => terminal.clear();
const fit = vi.fn();
const getGeometry = () => (ready ? { cols: terminal.cols, rows: terminal.rows } : null);
vi.mock('../useXTerm', () => ({
  useXTerm: (options: { onInput?: (data: string) => void }) => {
    onShellInput = options.onInput;
    return { ready, write, clear, fit, getGeometry };
  },
}));

export function sendLog(text: string) {
  sockets.at(-1)!.handlers.onData?.(new TextEncoder().encode(text));
}

export async function lines() {
  await new Promise<void>((resolve) => terminal.write('', resolve));
  const buffer = terminal.buffer.active;
  return Array.from({ length: buffer.length }, (_, i) =>
    buffer.getLine(i)?.translateToString(true),
  ).filter(Boolean);
}

export const podAddress = { resource: 'pod', namespace: 'default', name: 'example' };
export const workerProps = {
  connectionId: 'cluster',
  target: { ...podAddress, container: 'worker' },
  containers: ['worker', 'sidecar'],
};

export const workerCapabilities = {
  terminal: true,
  logs: true,
  defaultContainer: 'worker',
  containers: workerProps.containers,
};

export function setTerminalReady(value: boolean) {
  ready = value;
}

beforeEach(() => {
  sockets.length = 0;
  ready = true;
  terminal = new Terminal({ convertEol: true });
});
afterEach(() => {
  terminal.dispose();
  vi.restoreAllMocks();
});

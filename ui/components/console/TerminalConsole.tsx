import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Box, CircularProgress, Typography } from '@sistent/sistent';
import { consoleSocketUrl, type ConsoleTarget } from 'lib/console/protocol';
import { useConsoleSocket } from 'lib/console/useConsoleSocket';
import { describeConsoleClosed } from 'lib/console/errors';
import ConsoleErrorAlert from './ConsoleErrorAlert';
import { useXTerm } from './useXTerm';
import { useConsoleContainer } from './useConsoleContainer';
import ConsoleControls from './ConsoleControls';
import {
  ConsoleSurface,
  ConsoleToolbar,
  StatusText,
  TerminalMount,
  ToolbarEnd,
} from './console-styles';

export interface TerminalConsoleProps {
  connectionId: string;
  target: ConsoleTarget;
  defaultContainer?: string | undefined;
  /** Containers the user may attach to; from the capabilities endpoint. */
  containers?: string[];
  /** Rendered at the right of the toolbar, e.g. the host's fullscreen control. */
  toolbarEnd?: React.ReactNode;
  /** Held false while the pane is hidden, so a background tab holds no shell. */
  active?: boolean;
  /** Whether this console is the one on show, and so owns the panel's header. */
  focused?: boolean;
}

const encoder = new TextEncoder();

/**
 * An interactive shell in the target container.
 *
 * The socket is opened once per (connection, target) pair and closed when the
 * pane unmounts or goes inactive. There is no reconnect: the remote shell dies
 * with its socket, and quietly replacing it would give the user a fresh shell
 * still showing the dead one's scrollback.
 */
const TerminalConsole: React.FC<TerminalConsoleProps> = ({
  connectionId,
  target,
  defaultContainer,
  containers = [],
  toolbarEnd,
  active = true,
  focused = true,
}) => {
  const { resource, namespace, name } = target;

  // Switching container opens a shell in a different process namespace, so it is
  // a new console, not a reconfiguration of the running one.
  const [requestedContainer, setContainer] = useConsoleContainer(connectionId, target, containers);
  const container = requestedContainer || defaultContainer || '';
  const resourceKey = JSON.stringify([connectionId, resource, namespace ?? '', name]);
  const [attachment, setAttachment] = useState({
    resourceKey,
    socketContainer: container,
    resolvedContainer: container,
  });
  const sameAttachment =
    resourceKey === attachment.resourceKey &&
    (attachment.resolvedContainer || defaultContainer || '') === container;
  const socketContainer = sameAttachment ? attachment.socketContainer : container;
  if (!sameAttachment || attachment.resolvedContainer !== container) {
    setAttachment({ resourceKey, socketContainer, resolvedContainer: container });
  }
  const [query, setQuery] = useState('');

  // Depend on the target's fields, not on the object: callers pass an object
  // literal, and a new identity each render would tear the shell down and open
  // a new one on every parent re-render.
  const url = useMemo(
    () =>
      active
        ? consoleSocketUrl(connectionId, 'terminal', {
            resource,
            namespace,
            name,
            container: socketContainer || undefined,
          })
        : null,
    [active, connectionId, resource, namespace, name, socketContainer],
  );

  // The socket is created first so its stable `send`/`resize` can back the
  // terminal's input handlers. `write` is likewise stable, so passing it as the
  // socket's data sink below does not churn the socket.
  const terminalRef = useRef<((chunk: Uint8Array) => void) | null>(null);
  const onData = useCallback((chunk: Uint8Array) => terminalRef.current?.(chunk), []);

  const { status, capabilities, closed, send, resize } = useConsoleSocket({ url, onData });
  const failure = useMemo(() => describeConsoleClosed(closed, name), [closed, name]);

  const handleInput = useCallback((data: string) => send(encoder.encode(data)), [send]);
  const handleResize = useCallback(
    ({ cols, rows }: { cols: number; rows: number }) => resize(cols, rows),
    [resize],
  );

  const { containerRef, write, writeln, fit, getGeometry, search, ready } = useXTerm({
    onInput: handleInput,
    onResize: handleResize,
    scrollback: 5000,
  });
  terminalRef.current = write;

  // The remote pty is created at a default 80x24, so it must be told the real
  // geometry once the console attaches. fit() alone is not enough: it only
  // emits onResize when the geometry actually changes, and the terminal was
  // already fitted when it was created. Send the geometry explicitly.
  useEffect(() => {
    if (!ready || status !== 'open') return;
    fit();
    const geometry = getGeometry();
    if (geometry) {
      resize(geometry.cols, geometry.rows);
    }
  }, [ready, status, fit, getGeometry, resize]);

  // Report the outcome inside the terminal, where the user is already looking,
  // not only in a status bar they may have scrolled past.
  useEffect(() => {
    if (!closed || !ready) return;
    if (failure) {
      writeln(`\r\n\x1b[31m— console failed: ${failure.message} —\x1b[0m`);
    } else {
      writeln(`\r\n\x1b[2m— console ended (exit code ${closed.exitCode ?? 0}) —\x1b[0m`);
    }
  }, [closed, failure, ready, writeln]);

  // The user's pick wins; the server's default names the container only when none was
  // asked for, since it is resolved without regard to the requested one.
  const attachedContainer = container || capabilities?.defaultContainer;

  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', height: '100%', minHeight: 0 }}>
      <ConsoleToolbar>
        {/* Container and search render in the panel's header; see ConsoleControls. */}
        <ConsoleControls
          containers={containers}
          container={container}
          onContainerChange={setContainer}
          query={query}
          onQueryChange={setQuery}
          onSearch={search}
          focused={focused}
        />

        <StatusText $error={Boolean(failure)}>
          {failure
            ? 'Console failed'
            : status === 'open' && attachedContainer
              ? `Attached to ${attachedContainer}`
              : status === 'closed'
                ? `Exited${closed?.exitCode !== undefined ? ` (${closed.exitCode})` : ''}`
                : 'Connecting…'}
        </StatusText>

        <ToolbarEnd>{toolbarEnd}</ToolbarEnd>
      </ConsoleToolbar>

      {failure && (
        // Between the toolbar and the output, not over it: a stream that fails
        // part-way still has output worth reading.
        <Box sx={{ px: 1, pt: 1, maxHeight: '40%', overflowY: 'auto', flexShrink: 0 }}>
          <ConsoleErrorAlert error={failure} />
        </Box>
      )}

      <ConsoleSurface>
        <TerminalMount ref={containerRef} />
        {status === 'connecting' && (
          <Box
            sx={{
              position: 'absolute',
              inset: 0,
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              gap: '0.75rem',
            }}
          >
            <CircularProgress size={20} />
            <Typography variant="body2">Opening a shell…</Typography>
          </Box>
        )}
      </ConsoleSurface>
    </Box>
  );
};

export default TerminalConsole;

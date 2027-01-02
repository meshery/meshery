import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Box, CircularProgress, Typography } from '@sistent/sistent';
import { consoleSocketUrl } from 'lib/console/protocol';
import { useConsoleSocket, type UseConsoleSocket } from 'lib/console/useConsoleSocket';
import { describeConsoleClosed } from 'lib/console/errors';
import ConsoleErrorAlert from './ConsoleErrorAlert';
import { RESET_TERMINAL } from './terminal-reset';
import { useXTerm } from './useXTerm';
import { useConsoleContainer, type ConsoleContainerProps } from './useConsoleContainer';
import ConsoleControls from './ConsoleControls';
import {
  ConsoleSurface,
  ConsoleToolbar,
  StatusText,
  TerminalMount,
  ToolbarEnd,
} from './console-styles';

export interface TerminalConsoleProps extends ConsoleContainerProps {
  /** Rendered at the right of the toolbar, e.g. the host's fullscreen control. */
  toolbarEnd?: React.ReactNode;
  /** Whether this console is the one on show, and so owns the panel's header. */
  focused?: boolean;
}

const encoder = new TextEncoder();

/**
 * An interactive shell in the target container.
 *
 * The socket is opened once per (connection, target) pair and closed when the
 * pane unmounts or goes inactive. There is no reconnect: a shell cannot be
 * reattached once its socket closes, and quietly replacing it would give the
 * user a fresh shell still showing the old one's scrollback.
 */
const TerminalConsole: React.FC<TerminalConsoleProps> = (props) => {
  const {
    connectionId,
    target,
    containers = [],
    toolbarEnd,
    active = true,
    focused = true,
  } = props;
  const { resource, namespace, name } = target;

  // Switching container opens a shell in a different process namespace, so it is
  // a new console, not a reconfiguration of the running one.
  const [socketContainer, setContainer] = useConsoleContainer('terminal', props);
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

  // The terminal is created first, because the socket waits for it. Its input
  // handlers reach the socket through this ref.
  const socketRef = useRef<Pick<UseConsoleSocket, 'send' | 'resize'> | null>(null);
  const handleInput = useCallback(
    (data: string) => socketRef.current?.send(encoder.encode(data)),
    [],
  );
  const handleResize = useCallback(
    ({ cols, rows }: { cols: number; rows: number }) => socketRef.current?.resize(cols, rows),
    [],
  );

  const { containerRef, write, writeln, fit, getGeometry, search, ready } = useXTerm({
    onInput: handleInput,
    onResize: handleResize,
    scrollback: 5000,
  });

  // Each url is a different shell, so clear what the previous one left behind.
  useEffect(() => {
    if (ready && url) write(RESET_TERMINAL);
  }, [ready, url, write]);

  // Output that arrives before the terminal exists is lost, so open the shell
  // only once the terminal is ready.
  const { status, closed, send, resize } = useConsoleSocket({ url, enabled: ready, onData: write });
  socketRef.current = { send, resize };
  const failure = useMemo(() => describeConsoleClosed(closed, name), [closed, name]);
  const opening = status === 'connecting' || (Boolean(url) && !ready);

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

  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', height: '100%', minHeight: 0 }}>
      <ConsoleToolbar>
        {/* Container and search render in the panel's header; see ConsoleControls. */}
        <ConsoleControls
          containers={containers}
          container={socketContainer}
          onContainerChange={setContainer}
          query={query}
          onQueryChange={setQuery}
          onSearch={search}
          focused={focused}
        />

        <StatusText $error={Boolean(failure)}>
          {failure
            ? 'Console failed'
            : status === 'open'
              ? socketContainer
                ? `Attached to ${socketContainer}`
                : 'Attached (container unconfirmed)'
              : status === 'closed' && !opening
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
        {opening && (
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

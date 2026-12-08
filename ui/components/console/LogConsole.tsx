import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Box,
  Button,
  CachedIcon,
  CircularProgress,
  FormControl,
  InputLabel,
  MenuItem,
  PlayArrowIcon,
  Select,
  TimerIcon,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
  Typography,
} from '@sistent/sistent';
import { consoleSocketUrl, type ConsoleTarget } from 'lib/console/protocol';
import { useConsoleSocket } from 'lib/console/useConsoleSocket';
import { describeConsoleClosed } from 'lib/console/errors';
import ConsoleErrorAlert from './ConsoleErrorAlert';
import { useXTerm } from './useXTerm';
import ConsoleControls from './ConsoleControls';
import {
  ConsoleSurface,
  ConsoleToolbar,
  StatusText,
  TerminalMount,
  ToolbarEnd,
} from './console-styles';

export interface LogConsoleProps {
  connectionId: string;
  target: ConsoleTarget;
  /** Containers the user may switch between; from the capabilities endpoint. */
  containers?: string[];
  /** Rendered at the right of the toolbar, e.g. the host's fullscreen control. */
  toolbarEnd?: React.ReactNode;
  active?: boolean;
  /** Whether this console is the one on show, and so owns the panel's header. */
  focused?: boolean;
}

/** Tail depths offered in the toolbar. */
const TAIL_OPTIONS = [100, 500, 1000, 5000];

// RIS (ESC c) resets the terminal, including scrollback and the cursor line.
const RESET_TERMINAL = Uint8Array.of(0x1b, 0x63);

/**
 * A log tail for the target container.
 *
 * Changing any stream parameter — container, follow, tail depth, previous
 * instance — rebuilds the URL, which tears down the old stream and opens a new
 * one. That is not a shortcut: the Kubernetes API fixes these when the log
 * stream is created and offers no way to renegotiate them on a live stream.
 */
const LogConsole: React.FC<LogConsoleProps> = ({
  connectionId,
  target,
  containers = [],
  toolbarEnd,
  active = true,
  focused = true,
}) => {
  const { resource, namespace, name } = target;

  const [container, setContainer] = useState(target.container ?? '');
  const [follow, setFollow] = useState(true);
  const [timestamps, setTimestamps] = useState(false);
  const [previous, setPrevious] = useState(false);
  const [tailLines, setTailLines] = useState(500);
  const [query, setQuery] = useState('');
  const [paused, setPaused] = useState(false);

  // Whether the next stream should replay history. It must not after a resume:
  // the pane already holds everything the previous stream sent, and re-tailing
  // would duplicate the last `tailLines` of it beneath itself.
  const [replayHistory, setReplayHistory] = useState(true);

  const terminalWriteRef = useRef<((chunk: Uint8Array) => void) | null>(null);
  const onData = useCallback((chunk: Uint8Array) => terminalWriteRef.current?.(chunk), []);

  // Identifies the stream the *user* asked for. A pause is not a new stream, so
  // it is deliberately absent here: only a change to one of these wipes the pane
  // and replays from the top.
  const streamKey = `${container}|${follow}|${timestamps}|${previous}|${tailLines}`;

  const previousStreamKey = useRef(streamKey);

  const url = useMemo(
    () =>
      active && !paused
        ? consoleSocketUrl(
            connectionId,
            'logs',
            { resource, namespace, name, container: container || undefined },
            // Resuming asks for zero history: pausing tore the upstream stream
            // down, so anything produced while paused is gone either way, and
            // replaying the tail would duplicate what is already on screen.
            { follow, timestamps, previous, tailLines: replayHistory ? tailLines : 0 },
          )
        : null,
    [
      active,
      paused,
      connectionId,
      resource,
      namespace,
      name,
      container,
      follow,
      timestamps,
      previous,
      tailLines,
      replayHistory,
    ],
  );

  const { status, closed } = useConsoleSocket({ url, onData });
  const failure = useMemo(() => describeConsoleClosed(closed, name), [closed, name]);

  const { containerRef, write, clear, search } = useXTerm({
    readOnly: true,
    // Logs are the reason someone opens this pane; keep far more history than a
    // shell needs.
    scrollback: 20000,
  });
  terminalWriteRef.current = write;

  // A genuinely new stream replays history from the top, so the pane must start
  // empty or the replay would land beneath the previous stream's output. Keyed
  // on the user's parameters, not on the URL, so a pause/resume cycle — which
  // does change the URL — keeps its scrollback.
  useEffect(() => {
    if (previousStreamKey.current === streamKey) return;
    previousStreamKey.current = streamKey;
    // Queue the reset behind pending output from the old stream and ahead of new log bytes.
    write(RESET_TERMINAL);
    setReplayHistory(true);
  }, [streamKey, write]);

  const togglePaused = useCallback(() => {
    setPaused((current) => {
      // Closing the socket makes the server cancel the upstream log stream, so
      // this is real backpressure rather than a frozen viewport.
      if (!current) setReplayHistory(false);
      return !current;
    });
  }, []);

  const activeToggles = useMemo(
    () =>
      [follow && 'follow', timestamps && 'timestamps', previous && 'previous'].filter(
        Boolean,
      ) as string[],
    [follow, timestamps, previous],
  );

  const handleToggle = useCallback((_event: React.MouseEvent, next: string[]) => {
    const nextFollow = next.includes('follow');
    setFollow(nextFollow);
    if (!nextFollow) setPaused(false);
    setTimestamps(next.includes('timestamps'));
    setPrevious(next.includes('previous'));
  }, []);

  const statusText = () => {
    if (paused) return 'Paused — the upstream stream is closed';
    if (status === 'connecting') return 'Opening the log stream…';
    if (status === 'open') return follow ? 'Streaming…' : 'Loaded';
    if (failure) return 'Log stream failed';
    return follow ? 'Stream ended' : 'End of logs';
  };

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

        <FormControl size="small" sx={{ minWidth: 120 }}>
          <InputLabel id="log-tail-label">Tail</InputLabel>
          <Select
            labelId="log-tail-label"
            label="Tail"
            value={tailLines}
            onChange={(event) => setTailLines(Number(event.target.value))}
          >
            {TAIL_OPTIONS.map((lines) => (
              <MenuItem key={lines} value={lines}>
                {lines} lines
              </MenuItem>
            ))}
          </Select>
        </FormControl>

        {/*
         * Icon toggles rather than switch-plus-label: three labelled switches
         * pushed the search box and the pause control off the end of a panel
         * that the user can make narrow.
         */}
        {/*
         * A controlled multi-select group, not three standalone toggles:
         * ToggleButtonGroup clones its children and replaces their `onChange`
         * with its own, so per-button handlers would silently never fire.
         */}
        <ToggleButtonGroup size="small" value={activeToggles} onChange={handleToggle}>
          <ToggleButton value="follow" title="Follow the stream">
            <PlayArrowIcon width={16} height={16} fill="currentColor" />
          </ToggleButton>
          <ToggleButton value="timestamps" title="Show timestamps">
            <TimerIcon width={16} height={16} fill="currentColor" />
          </ToggleButton>
          <ToggleButton value="previous" title="Logs of the previous container instance">
            <CachedIcon width={16} height={16} fill="currentColor" />
          </ToggleButton>
        </ToggleButtonGroup>

        <Tooltip
          title={
            paused
              ? 'Resume streaming (output produced while paused is not backfilled)'
              : 'Pause: close the upstream log stream'
          }
        >
          {/* Pausing is meaningless without follow: there is no live stream to stop. */}
          <Box component="span" sx={{ display: 'inline-flex' }}>
            <Button size="small" variant="outlined" onClick={togglePaused} disabled={!follow}>
              {paused ? 'Resume' : 'Pause'}
            </Button>
          </Box>
        </Tooltip>
        <Button size="small" variant="outlined" onClick={clear}>
          Clear
        </Button>

        <StatusText $error={Boolean(failure)}>{statusText()}</StatusText>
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
            <Typography variant="body2">Opening the log stream…</Typography>
          </Box>
        )}
      </ConsoleSurface>
    </Box>
  );
};

export default LogConsole;

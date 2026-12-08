import React, { useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { ReactReduxContext } from 'react-redux';
import {
  Alert,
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
import { consoleSocketUrl } from 'lib/console/protocol';
import { useConsoleSocket } from 'lib/console/useConsoleSocket';
import {
  describeConsoleClosed,
  describeConsoleError,
  isTransientCapabilityError,
} from 'lib/console/errors';
import ProviderStoreWrapper from '@/store/ProviderStoreWrapper';
import ConsoleErrorAlert from './ConsoleErrorAlert';
import { useXTerm } from './useXTerm';
import { useConsoleContainer, type ConsoleContainerProps } from './useConsoleContainer';
import { getLogContainers, useConsoleCapabilities } from './useConsoleCapabilities';
import ConsoleControls from './ConsoleControls';
import {
  ConsoleSurface,
  ConsoleToolbar,
  StatusText,
  TerminalMount,
  ToolbarEnd,
} from './console-styles';

export interface LogConsoleProps extends ConsoleContainerProps {
  /** Rendered at the right of the toolbar, e.g. the host's fullscreen control. */
  toolbarEnd?: React.ReactNode;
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
 * Changing the container, Follow, tail depth, timestamps, or previous-instance
 * option rebuilds the URL and opens a new stream. Kubernetes fixes these
 * parameters when it opens a log stream and cannot change them on a live one.
 */
export const LogConsolePane: React.FC<
  LogConsoleProps & {
    retryCapabilityLookup?: (() => void) | undefined;
    unsupportedReason?: string | undefined;
  }
> = (props) => {
  const {
    connectionId,
    target,
    containers = [],
    toolbarEnd,
    active = true,
    awaitingCapabilities = false,
    retryCapabilityLookup,
    unsupportedReason,
    focused = true,
  } = props;
  const { resource, namespace, name } = target;

  const [container, setContainer] = useConsoleContainer('logs', props);
  const containerAvailable =
    !!container && (awaitingCapabilities || !props.containers || containers.includes(container));
  const [follow, setFollow] = useState(true);
  const [timestamps, setTimestamps] = useState(false);
  const [previous, setPrevious] = useState(false);
  const [tailLines, setTailLines] = useState(500);
  const [query, setQuery] = useState('');
  const [playback, setPlayback] = useState<'playing' | 'paused' | 'resuming'>('playing');
  const paused = playback === 'paused';
  if (!awaitingCapabilities && (playback === 'resuming' || (paused && !follow))) {
    setPlayback('playing');
  }

  // Keep the paused stream's history if Follow is toggled off and back on
  // while its capability lookup is unresolved.
  const streamKey = JSON.stringify([
    connectionId,
    resource,
    namespace ?? '',
    name,
    container,
    follow || (awaitingCapabilities && playback !== 'playing'),
    timestamps,
    previous,
    tailLines,
  ]);
  const [resumeStreamKey, setResumeStreamKey] = useState<string | null>(null);
  const replayHistory = resumeStreamKey !== streamKey;
  const bufferStreamKey = useRef<string | null>(streamKey);

  const url = useMemo(
    () =>
      active && !paused && containerAvailable
        ? consoleSocketUrl(
            connectionId,
            'logs',
            { resource, namespace, name, container },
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
      containerAvailable,
      follow,
      timestamps,
      previous,
      tailLines,
      replayHistory,
    ],
  );

  const { containerRef, write, clear, search, ready } = useXTerm({
    readOnly: true,
    // Logs are the reason someone opens this pane; keep far more history than a
    // shell needs.
    scrollback: 20000,
  });

  // Subscribe after the reset so the first frame always has a ready, clean terminal.
  const subscribedUrl = useRef<string | null>(null);
  const enabled = ready && !!url && (!awaitingCapabilities || url === subscribedUrl.current);
  useEffect(() => {
    const nextUrl = enabled ? url : null;
    if (
      ready &&
      bufferStreamKey.current !== null &&
      (bufferStreamKey.current !== streamKey ||
        (replayHistory && nextUrl && nextUrl !== subscribedUrl.current))
    ) {
      write(RESET_TERMINAL);
      bufferStreamKey.current = null;
      setResumeStreamKey(null);
    }
    if (nextUrl) bufferStreamKey.current = streamKey;
    subscribedUrl.current = nextUrl;
  }, [ready, enabled, url, streamKey, replayHistory, write]);
  const { status, closed, hasReceivedReady } = useConsoleSocket({
    url,
    enabled,
    onData: write,
  });
  const failure = useMemo(() => describeConsoleClosed(closed, name), [closed, name]);
  const opening =
    active &&
    !unsupportedReason &&
    !paused &&
    ((!enabled && !retryCapabilityLookup && (!ready || awaitingCapabilities)) ||
      status === 'connecting');

  const canResume = paused || (playback === 'resuming' && Boolean(retryCapabilityLookup));
  const togglePaused = useCallback(() => {
    if (canResume) {
      retryCapabilityLookup?.();
      setPlayback(awaitingCapabilities ? 'resuming' : 'playing');
    } else {
      if (hasReceivedReady()) setResumeStreamKey(streamKey);
      setPlayback('paused');
    }
  }, [canResume, retryCapabilityLookup, awaitingCapabilities, hasReceivedReady, streamKey]);

  const activeToggles = useMemo(
    () =>
      [follow && 'follow', timestamps && 'timestamps', previous && 'previous'].filter(
        Boolean,
      ) as string[],
    [follow, timestamps, previous],
  );

  const handleToggle = useCallback((_event: React.MouseEvent, next: string[]) => {
    setFollow(next.includes('follow'));
    setTimestamps(next.includes('timestamps'));
    setPrevious(next.includes('previous'));
  }, []);

  const unavailableMessage =
    unsupportedReason ||
    (!awaitingCapabilities && props.containers?.length === 0
      ? 'No containers are available for logs. Check the workload’s container list.'
      : undefined);

  const statusText = () => {
    if (paused) return 'Paused — the upstream stream is closed';
    if (opening) return 'Opening the log stream…';
    if (status === 'open') return follow ? 'Streaming…' : 'Loaded';
    if (failure) return 'Log stream failed';
    if (!containerAvailable || (retryCapabilityLookup && !enabled)) return 'Log stream unavailable';
    return follow ? 'Stream ended' : 'End of logs';
  };

  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', height: '100%', minHeight: 0 }}>
      <ConsoleToolbar>
        {/* Container and search render in the panel's header; see ConsoleControls. */}
        <ConsoleControls
          containers={containers}
          showSingleContainer={!containerAvailable}
          container={containerAvailable ? container : ''}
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

        {!enabled && !canResume && retryCapabilityLookup ? (
          <Button size="small" variant="outlined" onClick={retryCapabilityLookup}>
            Retry
          </Button>
        ) : (
          <Tooltip
            title={
              canResume
                ? 'Resume streaming (output produced while paused is not backfilled)'
                : 'Pause: close the upstream log stream'
            }
          >
            {/* Pausing is meaningless without follow: there is no live stream to stop. */}
            <Box component="span" sx={{ display: 'inline-flex' }}>
              <Button size="small" variant="outlined" onClick={togglePaused} disabled={!follow}>
                {canResume ? 'Resume' : 'Pause'}
              </Button>
            </Box>
          </Tooltip>
        )}
        <Button size="small" variant="outlined" onClick={clear}>
          Clear
        </Button>

        {!unavailableMessage && <StatusText $error={Boolean(failure)}>{statusText()}</StatusText>}
        <ToolbarEnd>{toolbarEnd}</ToolbarEnd>
      </ConsoleToolbar>

      {unavailableMessage && (
        <Alert
          severity="info"
          variant="outlined"
          sx={{ flexShrink: 0, whiteSpace: 'normal', overflowWrap: 'anywhere' }}
        >
          {unavailableMessage}
        </Alert>
      )}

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
            <Typography variant="body2">Opening the log stream…</Typography>
          </Box>
        )}
      </ConsoleSurface>
    </Box>
  );
};

const StandaloneLogConsole: React.FC<LogConsoleProps> = (props) => {
  const { connectionId, target, containers, defaultContainer, active = true } = props;
  const needsDefault = !target.container && !defaultContainer && containers?.length !== 1;
  const { currentData, isFetching, error, refetch } = useConsoleCapabilities(
    connectionId,
    target,
    active && needsDefault && !props.awaitingCapabilities,
  );
  const lookupError = error && (
    <ConsoleErrorAlert error={describeConsoleError(error, target.name)} />
  );
  if (error && !isTransientCapabilityError(error)) return lookupError;

  const unsupportedReason =
    !error && currentData && !currentData.logs
      ? currentData.reason || 'Logs are unavailable for this resource.'
      : undefined;
  const capabilities = currentData?.logs ? currentData : undefined;
  const awaitingDefault = needsDefault && (!active || isFetching || Boolean(error));
  return (
    <>
      {lookupError}
      <LogConsolePane
        {...props}
        unsupportedReason={unsupportedReason}
        containers={getLogContainers(currentData) ?? containers}
        defaultContainer={capabilities?.defaultContainer ?? defaultContainer}
        awaitingCapabilities={props.awaitingCapabilities || awaitingDefault}
        retryCapabilityLookup={error && !isFetching ? refetch : undefined}
      />
    </>
  );
};

const LogConsole: React.FC<LogConsoleProps> = (props) => {
  const hostContext = useContext(ReactReduxContext);
  return (
    <ProviderStoreWrapper>
      <StandaloneLogConsole
        {...props}
        toolbarEnd={
          <ReactReduxContext.Provider value={hostContext}>
            {props.toolbarEnd}
          </ReactReduxContext.Provider>
        }
      />
    </ProviderStoreWrapper>
  );
};
export default LogConsole;

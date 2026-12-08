import React, { useCallback, useState } from 'react';
import {
  Alert,
  Box,
  CircularProgress,
  FullScreenExitIcon,
  FullScreenIcon,
  IconButton,
  Tooltip,
} from '@sistent/sistent';
import { useGetConsoleCapabilitiesQuery } from '@meshery/schemas/mesheryApi';
import type { ConsoleKind, ConsoleTarget } from 'lib/console/protocol';
import { describeConsoleError } from 'lib/console/errors';
import ConsoleErrorAlert from './ConsoleErrorAlert';
import TerminalConsole from './TerminalConsole';
import { LogConsolePane } from './LogConsole';
import { ConsolePaneHost } from './console-styles';

export interface ConsolePanelProps {
  connectionId: string;
  target: ConsoleTarget;
  kind: ConsoleKind;
  active?: boolean;
  /** Hides the fullscreen control, e.g. where the host already owns that chrome. */
  allowFullScreen?: boolean;
  /**
   * Whether this console is the one on show. Distinct from `active`, which keeps a
   * hidden console's socket alive: a backgrounded tab still holds its shell, but
   * only the focused one puts its controls in the panel's header.
   */
  focused?: boolean;
}

const ConsolePanel: React.FC<ConsolePanelProps> = ({
  connectionId,
  target,
  kind,
  active = true,
  allowFullScreen = true,
  focused = true,
}) => {
  const [fullScreen, setFullScreen] = useState(false);
  const toggleFullScreen = useCallback(() => setFullScreen((current) => !current), []);

  // The generated argument type is flat, so the target is spread rather than
  // nested. RTK serializes the argument for its cache key, so an object literal
  // here does not re-fetch on every render.
  const {
    data,
    currentData: capabilities,
    isLoading,
    isFetching,
    error,
  } = useGetConsoleCapabilitiesQuery(
    {
      connectionId,
      resource: target?.resource,
      name: target?.name,
      namespace: target?.namespace,
      container: target?.container,
    },
    { skip: !active || !connectionId || !target?.name || !target?.resource },
  );
  if (!active) return null;

  if (isLoading) {
    return (
      <Box sx={{ display: 'flex', justifyContent: 'center', p: 4 }}>
        <CircularProgress size={24} />
      </Box>
    );
  }

  const lookupError = error && (
    <ConsoleErrorAlert error={describeConsoleError(error, target?.name)} />
  );
  if (error) {
    const status =
      'originalStatus' in error
        ? error.originalStatus
        : 'status' in error
          ? error.status
          : undefined;
    const transient =
      status === 'FETCH_ERROR' ||
      status === 'TIMEOUT_ERROR' ||
      status === 408 ||
      status === 429 ||
      (typeof status === 'number' && status >= 500);
    if (!data || !transient) return lookupError;
  }

  const supported = kind === 'terminal' ? capabilities?.terminal : capabilities?.logs;
  const awaitingCapabilities = Boolean(error) || (isFetching && !capabilities);
  if (!supported && !awaitingCapabilities) {
    return (
      <Alert severity="info" variant="outlined">
        {capabilities?.reason ?? `This resource does not support a ${kind} console.`}
      </Alert>
    );
  }

  // The fullscreen control lives at the right of the console's own toolbar. It
  // used to float over the top-right of the pane, where it sat on top of the log
  // toolbar's controls.
  const fullScreenControl = allowFullScreen ? (
    <Tooltip title={fullScreen ? 'Exit fullscreen' : 'Fullscreen'}>
      <IconButton
        size="small"
        aria-label={fullScreen ? 'Exit fullscreen' : 'Enter fullscreen'}
        onClick={toggleFullScreen}
      >
        {/*
         * `fill="currentColor"`: unlike sistent's other icons these two take no
         * `fill` prop, and their path carries no fill attribute — so SVG
         * defaults it to black, which vanishes against a dark terminal. Setting
         * it on the root svg is inherited by the path, and `currentColor`
         * tracks the IconButton's own colour in either theme.
         */}
        {fullScreen ? (
          <FullScreenExitIcon width={16} height={16} fill="currentColor" />
        ) : (
          <FullScreenIcon width={16} height={16} fill="currentColor" />
        )}
      </IconButton>
    </Tooltip>
  ) : null;

  const pane =
    kind === 'terminal' ? (
      <TerminalConsole
        connectionId={connectionId}
        target={target}
        defaultContainer={capabilities?.defaultContainer}
        awaitingCapabilities={awaitingCapabilities}
        containers={capabilities?.containers ?? []}
        toolbarEnd={fullScreenControl}
        focused={focused}
      />
    ) : (
      <LogConsolePane
        connectionId={connectionId}
        target={target}
        defaultContainer={capabilities?.defaultContainer}
        containers={capabilities?.containers ?? []}
        toolbarEnd={fullScreenControl}
        awaitingCapabilities={awaitingCapabilities}
        lookupFailed={Boolean(error) && !isFetching}
        focused={focused}
      />
    );

  // One host element in both states, toggled by a style prop. Swapping the
  // wrapper element instead would move the console in the element tree, and
  // React would unmount and remount it — killing a live shell every time the
  // user hit fullscreen.
  return (
    <ConsolePaneHost $fullScreen={fullScreen}>
      {lookupError}
      {pane}
    </ConsolePaneHost>
  );
};

export default ConsolePanel;

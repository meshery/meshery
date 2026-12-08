import React, { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Alert,
  Box,
  CircularProgress,
  FullScreenExitIcon,
  FullScreenIcon,
  IconButton,
  Tooltip,
} from '@sistent/sistent';
import { mesheryApi } from '@meshery/schemas/mesheryApi';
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

  const { resource, name, namespace, container } = target ?? {};
  const lookup = useMemo(
    () =>
      active && connectionId && resource && name
        ? { connectionId, resource, name, namespace, container }
        : null,
    [active, connectionId, resource, name, namespace, container],
  );
  const [getCapabilities, result, { lastArg }] =
    mesheryApi.endpoints.getConsoleCapabilities.useLazyQuery();
  useEffect(() => {
    if (!lookup) return undefined;
    const request = getCapabilities(lookup);
    return () => request.unsubscribe();
  }, [getCapabilities, lookup]);
  if (!active) return null;

  const pending = lookup !== null && (lastArg !== lookup || result.isFetching);
  const error = lookup && !pending ? result.error : undefined;
  const capabilities = lookup && !pending && !error ? result.currentData : undefined;
  if (pending && !result.data) {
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
    if (!result.data || !transient) return lookupError;
  }

  const supported = kind === 'terminal' ? capabilities?.terminal : capabilities?.logs;
  const awaitingCapabilities = Boolean(error) || pending;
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
        lookupFailed={Boolean(error)}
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

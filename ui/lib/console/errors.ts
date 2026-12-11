/**
 * Turning a failed console into something a human can act on.
 *
 * A console fails through one of two channels, and both carry a MeshKit error:
 *
 * - The capabilities request is plain REST. The schemas base query parses the
 *   server's MeshKit envelope onto `error.meshkit`, so the short description,
 *   long description, probable causes and suggested remediations are all here.
 * - The console socket ends with an `error` control frame. The browser cannot
 *   read a refused WebSocket handshake, so the server reports even a console
 *   that failed before it started this way. The frame carries only the MeshKit
 *   code and short description; the rest is one click away in the error code
 *   reference, which is why every description links there.
 *
 * Rendering "something went wrong" over the top of that throws away everything
 * the server took the trouble to say.
 */

import type { MeshkitError } from '@meshery/schemas/api';
import { MESHERY_DOCS_URL } from '@/constants/endpoints';
import { hasMeshkitError } from '@/utils/helpers/meshkitError';
import type { ConsoleClosed } from './consoleSocket';

/**
 * MeshKit codes of the console errors the UI branches on. Mirrors the constants
 * in `server/console/error.go`.
 */
export const CONSOLE_ERROR_CODES = {
  targetNotFound: 'meshery-server-1509',
  driverInit: 'meshery-server-1514',
} as const;

/**
 * A failed console, as the MeshKit error that explains it. Whatever channel the
 * error arrived on, the fields mean what they mean in the server's envelope; a
 * socket error simply leaves the detail lists empty.
 */
export interface ConsoleErrorDescription extends MeshkitError {
  /** A purpose-written explanation, shown ahead of the server's own detail. */
  detail?: string;
  /** The code's entry in the error code reference. */
  referenceUrl?: string;
}

/** The error code reference entry for a MeshKit code. */
export const errorReferenceUrl = (code?: string): string | undefined =>
  code ? `${MESHERY_DOCS_URL}/reference/error-codes#${code}` : undefined;

const nonEmpty = (lines?: string[]): string[] =>
  (lines ?? []).filter((line) => typeof line === 'string' && line.trim() !== '');

const describe = (
  message: string,
  rest: Omit<Partial<ConsoleErrorDescription>, 'message'> = {},
): ConsoleErrorDescription => ({
  ...rest,
  message,
  longDescription: nonEmpty(rest.longDescription),
  probableCause: nonEmpty(rest.probableCause),
  suggestedRemediation: nonEmpty(rest.suggestedRemediation),
  referenceUrl: errorReferenceUrl(rest.code),
});

/**
 * A missing target gets a purpose-written message rather than the server's: the
 * resource is addressed from a MeshSync-cached view, so "not found" almost always
 * means the view is showing something the cluster has since deleted, which is a
 * very different thing from a typo, and worth saying out loud.
 */
const describeTargetNotFound = (
  targetName: string | undefined,
  rest: Omit<Partial<ConsoleErrorDescription>, 'message'>,
): ConsoleErrorDescription => {
  const subject = targetName ? `"${targetName}"` : 'This resource';
  return describe(`${subject} no longer exists in the cluster.`, {
    ...rest,
    detail:
      'It is still listed here because this view is served from MeshSync’s cache, which has not caught up yet.',
  });
};

export function isTransientCapabilityError(error: object): boolean {
  if (hasMeshkitError(error) && error.meshkit.code === CONSOLE_ERROR_CODES.driverInit) return false;
  const status =
    'originalStatus' in error ? error.originalStatus : 'status' in error ? error.status : undefined;
  return (
    status === 'FETCH_ERROR' ||
    status === 'TIMEOUT_ERROR' ||
    status === 408 ||
    status === 429 ||
    (typeof status === 'number' && status >= 500)
  );
}

/** Describes why resolving a target's capabilities failed. */
export const describeConsoleError = (
  error: unknown,
  targetName?: string,
): ConsoleErrorDescription => {
  if ((error as { status?: unknown } | undefined)?.status === 'FETCH_ERROR') {
    return describe('Could not reach the Meshery server.');
  }
  if (!hasMeshkitError(error)) {
    return describe('Could not determine what this resource supports.');
  }

  const { message, ...rest } = error.meshkit;
  if (rest.code === CONSOLE_ERROR_CODES.targetNotFound) {
    return describeTargetNotFound(targetName, rest);
  }
  return describe(message, rest);
};

/**
 * Describes why a console socket ended badly. Returns null for a console that
 * ended as intended.
 */
export const describeConsoleClosed = (
  closed: ConsoleClosed | null,
  targetName?: string,
): ConsoleErrorDescription | null => {
  if (!closed || closed.graceful) return null;

  if (closed.code === CONSOLE_ERROR_CODES.targetNotFound) {
    return describeTargetNotFound(targetName, { code: closed.code });
  }
  if (closed.code || closed.message) {
    return describe(closed.message || 'The console failed.', { code: closed.code });
  }

  // The socket died without the server saying why, so there is no MeshKit error
  // to show: the network, a proxy, or the server itself went away. Whether the
  // console ever started is still worth telling apart.
  return describe(
    closed.opened
      ? 'The connection to the console was lost.'
      : 'Could not connect to the console. Check that the Meshery server is reachable and that any proxy in front of it forwards WebSocket upgrades.',
  );
};

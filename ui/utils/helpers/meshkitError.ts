import type { MeshkitError, MeshkitFetchBaseQueryError } from '@meshery/schemas/api';

/**
 * Result of formatting an RTK Query error for the user-facing notification
 * layer. The notification system renders `message` through `BasicMarkdown`
 * (see `ThemeResponsiveSnackbar` in `theme/snackbar.tsx`), which means the
 * formatter can use markdown — bold, lists, italics — to surface multiple
 * lines of MeshKit metadata in a single toast.
 */
export interface FormattedApiError {
  /** Markdown string ready for `BasicMarkdown`. */
  message: string;
  /** The MeshKit metadata block, if the response carried one. */
  meshkit?: MeshkitError;
}

const readProperty = (value: unknown, key: string): unknown => {
  if (!value || typeof value !== 'object') return undefined;
  try {
    return (value as Record<string, unknown>)[key];
  } catch {
    return undefined;
  }
};

/**
 * Type-guard that narrows an unknown RTK Query error to one carrying a
 * MeshKit envelope. The schemas package's `withMeshkitErrorTransform`
 * baseQuery wrapper sets `error.meshkit` — message, code, severity and the
 * `probableCause`/`suggestedRemediation`/`longDescription` detail arrays — on
 * every non-2xx JSON response that matches the MeshKit shape. Since
 * @meshery/schemas v1.3.37 (meshery/schemas#1081) the wrapper reads the
 * server's camelCase spellings with a snake_case fallback, so the detail
 * arrays arrive fully populated. Callers can therefore read `error.meshkit`
 * directly, without manual casting or re-parsing the raw response body.
 */
export const hasMeshkitError = (
  error: unknown,
): error is MeshkitFetchBaseQueryError & { meshkit: MeshkitError } => {
  if (!error || typeof error !== 'object') return false;
  const candidate = readProperty(error, 'meshkit');
  return (
    !!candidate &&
    typeof candidate === 'object' &&
    typeof readProperty(candidate, 'message') === 'string'
  );
};

/**
 * Render a MeshKit error to a markdown string suitable for the snackbar.
 *
 * Layout:
 *   **<message>**            ← bold title
 *   *Try:*
 *   - <remediation 1>        ← bullet list
 *   - <remediation 2>
 *   `<code>`                 ← muted reference for support tickets
 *
 * Sections are emitted only when their source data is non-empty, so a
 * minimally-populated MeshKit response (just `message`) renders as a single
 * bold line and degrades gracefully. Empty or whitespace-only messages,
 * remediation entries, and codes are omitted; malformed remediation values
 * are ignored instead of throwing.
 */
const nonEmptyString = (value: unknown): string | undefined =>
  typeof value === 'string' && value.trim().length > 0 ? value.trim() : undefined;

const getRemediations = (suggestedRemediation: unknown): string[] => {
  const remediations: string[] = [];
  try {
    if (Array.isArray(suggestedRemediation)) {
      for (let index = 0; index < suggestedRemediation.length; index += 1) {
        const remediation = nonEmptyString(readProperty(suggestedRemediation, String(index)));
        if (remediation) remediations.push(remediation);
      }
    }
  } catch {
    return remediations;
  }
  return remediations;
};

export const TELEMETRY_CONNECTION_NOT_CONNECTED_CODE = 'meshery-server-1548';

export const getApiErrorCode = (error: unknown): string | undefined => {
  const meshkitCode = nonEmptyString(readProperty(readProperty(error, 'meshkit'), 'code'));
  if (meshkitCode) return meshkitCode;
  return (
    nonEmptyString(readProperty(readProperty(error, 'data'), 'code')) ??
    nonEmptyString(readProperty(error, 'code'))
  );
};

export const isTelemetryNotConnectedError = (error: unknown): boolean =>
  getApiErrorCode(error) === TELEMETRY_CONNECTION_NOT_CONNECTED_CODE;

export const formatMeshkitErrorMarkdown = (
  meshkit: MeshkitError,
  fallbackMessage?: string,
): string => {
  const lines: string[] = [];
  const title =
    nonEmptyString(readProperty(meshkit, 'message')) ??
    nonEmptyString(fallbackMessage) ??
    'Request failed';
  lines.push(`**${title}**`);

  const remediations = getRemediations(readProperty(meshkit, 'suggestedRemediation'));
  if (remediations.length > 0) {
    lines.push('');
    lines.push('*Try:*');
    for (const remediation of remediations) {
      lines.push(`- ${remediation.trim()}`);
    }
  }

  const code = nonEmptyString(readProperty(meshkit, 'code'));
  if (code) {
    lines.push('');
    lines.push(`\`${code}\``);
  }

  return lines.join('\n');
};

/**
 * Extract a single best-effort string from a non-MeshKit RTK Query error or
 * any thrown value. Mirrors the legacy `error?.data` / `error?.message`
 * pattern that scattered through the codebase before the MeshKit envelope
 * landed, so callers that fall through this branch keep their previous UX.
 */
const extractFallbackMessage = (error: unknown): string | undefined => {
  const direct = nonEmptyString(error);
  if (direct) return direct;
  if (!error || typeof error !== 'object') return undefined;

  // RTK FetchBaseQueryError shape: { status, data }
  const data = readProperty(error, 'data');
  const dataMessage = nonEmptyString(data);
  if (dataMessage) return dataMessage;
  if (data && typeof data === 'object') {
    const nestedMessage =
      nonEmptyString(readProperty(data, 'error')) ?? nonEmptyString(readProperty(data, 'message'));
    if (nestedMessage) return nestedMessage;
  }

  // SerializedError / generic Error shape: { message }
  return (
    nonEmptyString(readProperty(error, 'message')) ?? nonEmptyString(readProperty(error, 'error'))
  );
};

/**
 * Format any RTK Query error (with or without MeshKit metadata) into a
 * markdown string and the originating MeshKit block. When `meshkit` is
 * absent the result is a single-line message — identical to the pre-v1.2.2
 * UX — so this function is safe to call unconditionally on every error.
 *
 * @param error          The error returned by `useMutation()`/`useQuery()` or
 *                       caught from `.unwrap()`. Typed as `unknown` because
 *                       call sites disagree on the wire type.
 * @param fallbackTitle  Human-friendly description of the failed operation
 *                       (e.g. "Failed to create workspace") used when the
 *                       wire payload doesn't carry a usable message.
 */
export const formatApiError = (error: unknown, fallbackTitle?: string): FormattedApiError => {
  const defaultFallback = nonEmptyString(fallbackTitle) ?? 'An unexpected error occurred';

  try {
    const meshkit = readProperty(error, 'meshkit');
    if (
      !!meshkit &&
      typeof meshkit === 'object' &&
      typeof readProperty(meshkit, 'message') === 'string'
    ) {
      return {
        message: formatMeshkitErrorMarkdown(meshkit, defaultFallback),
        meshkit: meshkit as MeshkitError,
      };
    }
    if (!!meshkit && typeof meshkit === 'object') {
      return { message: `**${defaultFallback}**`, meshkit: meshkit as MeshkitError };
    }

    const fallback = extractFallbackMessage(error) ?? defaultFallback;
    return { message: fallback };
  } catch {
    return { message: defaultFallback };
  }
};

/**
 * Format an error as `<context>: <reason>`. When the error carries no reason,
 * `formatApiError` already titles the message with the context (bold for a
 * MeshKit envelope), so it is returned as is rather than repeating the context.
 */
export const formatApiErrorWithContext = (error: unknown, context: string): string => {
  const { message } = formatApiError(error, context);
  const alreadyTitled = message === context || message.startsWith(`**${context}**`);
  return alreadyTitled ? message : `${context}: ${message}`;
};

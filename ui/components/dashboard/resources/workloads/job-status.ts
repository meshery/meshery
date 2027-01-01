import { safeJsonParse } from '../../../../utils/json-utils';

type JobCondition = { type?: string; status?: string };

// In the order of precedence of `kubectl get jobs`, which also reports Terminating
// for a Job that is being deleted.
const REPORTED_CONDITIONS = [
  'Complete',
  'Failed',
  'Suspended',
  'FailureTarget',
  'SuccessCriteriaMet',
];

/** Returns the Job's status, or '' when its status is missing or invalid. */
export function getJobStatus(statusAttribute?: string | null): string {
  const status = safeJsonParse(statusAttribute);
  if (!status) return '';

  const conditions: JobCondition[] = Array.isArray(status.conditions) ? status.conditions : [];
  return (
    REPORTED_CONDITIONS.find((type) =>
      conditions.some((condition) => condition?.type === type && condition.status === 'True'),
    ) ?? 'Running'
  );
}

/**
 * Returns succeeded / expected pods in the format of `kubectl get jobs`, or ''
 * when the Job's spec or status is missing or invalid.
 */
export function getJobCompletions(
  specAttribute?: string | null,
  statusAttribute?: string | null,
): string {
  const spec = safeJsonParse(specAttribute);
  const status = safeJsonParse(statusAttribute);
  if (!spec || !status) return '';

  const succeeded = status.succeeded ?? 0;
  if (spec.completions != null) return `${succeeded}/${spec.completions}`;

  // Without spec.completions (a work queue), one successful pod completes the Job.
  const parallelism = spec.parallelism ?? 1;
  return parallelism > 1 ? `${succeeded}/1 of ${parallelism}` : `${succeeded}/1`;
}

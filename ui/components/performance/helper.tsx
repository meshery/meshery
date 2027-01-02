import { v4 as uuid } from 'uuid';
import { ctxUrl } from '../../utils/multi-ctx';

/**
 * generateTestName takes in test name and service mesh name
 * and generates a random name (if test name is an empty string or is falsy) or
 * will return the given name
 */
export const generateTestName = (name: string, meshName: string): string => {
  if (!name || name.trim() === '') {
    const mesh = meshName === '' || meshName === 'None' ? 'No mesh' : meshName;
    return `${mesh}_${new Date().getTime()}`;
  }

  return name;
};

export function generateUUID(): string {
  return uuid();
}

/**
 * Constructs the SSE run URL for a performance profile, properly joining
 * query parameters whether or not Kubernetes contexts are selected.
 */
export function buildPerformanceRunUrl(
  id: string,
  selectedK8sContexts?: string[] | null,
  params?: string,
): string {
  const baseURL = ctxUrl(`/api/user/performance/profiles/${id}/run`, selectedK8sContexts);
  const queryParts = ['cert=true'];
  if (params) {
    queryParts.push(params);
  }
  const queryString = queryParts.join('&');
  return `${baseURL}${baseURL.includes('?') ? '&' : '?'}${queryString}`;
}

type CalendarRange = Date[] | { start: Date; end: Date };

/**
 * getCalendarRangeBounds returns the first and last date of a
 * react-big-calendar range. Day and Week views pass an array of the visible
 * dates, Month view passes { start, end }. Returns null when the range has
 * no dates, so callers can skip the update instead of falling back silently.
 */
export function getCalendarRangeBounds(
  range: CalendarRange | null | undefined,
): { start: Date; end: Date } | null {
  if (Array.isArray(range)) {
    if (range.length === 0) return null;
    return { start: range[0], end: range[range.length - 1] };
  }
  if (!range?.start || !range?.end) return null;
  return { start: range.start, end: range.end };
}

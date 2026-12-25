import { useCallback, useMemo, useRef } from 'react';
import { useRouter } from 'next/router';
import { useNotification } from './useNotification';
import { EVENT_TYPES } from '../../lib/event-types';

/**
 * Persistent table state backed by URL query parameters.
 *
 * Each table gets a short `tableKey` prefix (e.g. "con" for connections,
 * "des" for designs) so multiple tables can co-exist on the same page without
 * colliding. Pagination, sort, and search are serialised as:
 *
 *   <key>_page  – current page (omitted when 0)
 *   <key>_ps    – page size   (omitted when equal to the default)
 *   <key>_sort  – sort string, e.g. "name asc"
 *   <key>_q     – search query
 *
 * Additional per-table filter fields are passed through `defaults.filters`
 * and appear as `<key>_<fieldName>` params.
 *
 * Deep-links to a specific row use a caller-provided `rowParam` (defaults to
 * `<key>_row`). The parent component writes the param when a row is expanded;
 * `copyRowDeepLink` writes the URL to the clipboard.
 */

export interface TableUrlState<F extends Record<string, string> = Record<string, string>> {
  page: number;
  pageSize: number;
  sortOrder: string;
  search: string;
  filters: F;
}

interface UseTableUrlStateOptions<F extends Record<string, string>> {
  /** Short, stable identifier, e.g. "con", "des", "fil". */
  tableKey: string;
  /**
   * Optional name for the row-id URL parameter used by deeplinks.
   * Defaults to `<tableKey>_row`.
   */
  rowParam?: string;
  defaults: {
    page?: number;
    pageSize?: number;
    sortOrder?: string;
    search?: string;
    /** Default values for each custom filter field. */
    filters?: F;
  };
}

/**
 * Reads a single-valued query param as a whole safe integer of at least `min`.
 *
 * Anything else falls back: repeated params, numeric prefixes ("3abc"),
 * decimals, signs, values below `min` (a negative page, a zero page size that
 * makes the grid's page count infinite) and integers too large to represent
 * exactly.
 */
function parseIntSafe(value: string | string[] | undefined, fallback: number, min: number): number {
  if (typeof value !== 'string' || !/^\d+$/.test(value)) return fallback;
  const n = Number(value);
  return Number.isSafeInteger(n) && n >= min ? n : fallback;
}

/**
 * Reads a single-valued query param as-is.
 *
 * Next.js already decodes `router.query` values, and `router.replace` encodes
 * them again on write. Decoding here a second time throws `URIError` on a
 * literal `%` (e.g. searching for "100%") and rewrites text that merely looks
 * like an escape sequence ("%41" would come back as "A").
 */
function readStringParam(value: string | string[] | undefined): string {
  return typeof value === 'string' ? value : '';
}

export function useTableUrlState<F extends Record<string, string> = Record<string, string>>(
  options: UseTableUrlStateOptions<F>,
) {
  const router = useRouter();
  const { notify } = useNotification();
  const { tableKey, defaults, rowParam } = options;
  const prefix = `${tableKey}_`;
  const resolvedRowParam = rowParam ?? `${prefix}row`;

  // Keep stable refs so callbacks don't re-create when router or defaults change.
  const routerRef = useRef(router);
  routerRef.current = router;
  const defaultsRef = useRef(defaults);
  defaultsRef.current = defaults;

  const tableState = useMemo<TableUrlState<F>>(() => {
    const { query } = router;

    const page = parseIntSafe(query[`${prefix}page`], defaults.page ?? 0, 0);
    const pageSize = parseIntSafe(query[`${prefix}ps`], defaults.pageSize ?? 10, 1);
    const sortOrder = readStringParam(query[`${prefix}sort`]) || defaults.sortOrder || '';
    const search = readStringParam(query[`${prefix}q`]);

    const filters: Record<string, string> = {};
    if (defaults.filters) {
      for (const key of Object.keys(defaults.filters)) {
        const raw = readStringParam(query[`${prefix}${key}`]);
        filters[key] = raw || defaults.filters[key] || '';
      }
    }

    return { page, pageSize, sortOrder, search, filters: filters as F };
  }, [router.query, tableKey]);

  const updateTableState = useCallback(
    (updates: Partial<TableUrlState<F>>) => {
      const { query: currentQuery } = routerRef.current;
      const next: Record<string, string | undefined> = { ...currentQuery } as Record<
        string,
        string | undefined
      >;

      if (updates.page !== undefined) {
        if (updates.page === 0) delete next[`${prefix}page`];
        else next[`${prefix}page`] = String(updates.page);
      }

      if (updates.pageSize !== undefined) {
        if (updates.pageSize === (defaultsRef.current.pageSize ?? 10)) delete next[`${prefix}ps`];
        else next[`${prefix}ps`] = String(updates.pageSize);
      }

      if (updates.sortOrder !== undefined) {
        if (!updates.sortOrder || updates.sortOrder === defaultsRef.current.sortOrder)
          delete next[`${prefix}sort`];
        else next[`${prefix}sort`] = updates.sortOrder;
      }

      if (updates.search !== undefined) {
        if (!updates.search) delete next[`${prefix}q`];
        else next[`${prefix}q`] = updates.search;
      }

      if (updates.filters) {
        for (const [key, value] of Object.entries(updates.filters)) {
          const paramKey = `${prefix}${key}`;
          if (!value || value === (defaultsRef.current.filters as Record<string, string>)?.[key])
            delete next[paramKey];
          else next[paramKey] = value;
        }
      }

      // Remove undefined entries so router.replace gets a clean query object.
      const cleanQuery = Object.fromEntries(
        Object.entries(next).filter(([, v]) => v !== undefined),
      );

      routerRef.current.replace(
        { pathname: routerRef.current.pathname, query: cleanQuery },
        undefined,
        { shallow: true },
      );
    },
    [prefix],
  );

  /**
   * Builds a shareable URL that points directly to `rowId` in this table.
   * All current table-state params are preserved so the recipient lands on
   * the same view, with just the row expanded.
   */
  const buildRowDeepLink = useCallback(
    (rowId: string): string => {
      const { query } = routerRef.current;
      const params = new URLSearchParams();
      for (const [k, v] of Object.entries(query)) {
        if (v === undefined) continue;
        if (Array.isArray(v)) {
          v.forEach((val) => params.append(k, val));
        } else {
          params.set(k, v);
        }
      }
      if (rowId) params.set(resolvedRowParam, rowId);
      else params.delete(resolvedRowParam);

      const url = new URL(window.location.href);
      url.search = params.toString();
      return url.toString();
    },
    [resolvedRowParam],
  );

  /**
   * Copies a deeplink for the given row to the clipboard.
   */
  const copyRowDeepLink = useCallback(
    async (rowId: string) => {
      const url = buildRowDeepLink(rowId);
      try {
        await navigator.clipboard.writeText(url);
        notify({ message: 'Link copied to clipboard', event_type: EVENT_TYPES.SUCCESS });
      } catch (err: unknown) {
        // Fallback for non-secure contexts (http in dev)
        let ta: HTMLTextAreaElement | null = null;
        try {
          ta = document.createElement('textarea');
          ta.value = url;
          document.body.appendChild(ta);
          ta.select();
          const copied = document.execCommand('copy');
          if (!copied) {
            throw new Error('execCommand copy returned false');
          }
          notify({ message: 'Link copied to clipboard', event_type: EVENT_TYPES.SUCCESS });
        } catch (fallbackErr: unknown) {
          notify({ message: 'Failed to copy link', event_type: EVENT_TYPES.ERROR });
        } finally {
          if (ta?.parentNode) {
            ta.parentNode.removeChild(ta);
          }
        }
      }
    },
    [buildRowDeepLink, notify],
  );

  const setPageSize = useCallback(
    (pageSize: number) => updateTableState({ pageSize, page: 0 }),
    [updateTableState],
  );

  return { tableState, updateTableState, setPageSize, copyRowDeepLink, buildRowDeepLink };
}

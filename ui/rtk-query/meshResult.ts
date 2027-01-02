import { useCallback } from 'react';
import {
  useGetPerformanceResultsQuery as useSchemasGetPerformanceResultsQuery,
  useLazyGetPerformanceResultsQuery as useSchemasLazyGetPerformanceResultsQuery,
  type GetPerformanceResultsApiArg,
} from '@meshery/schemas/mesheryApi';

export interface GetResultsQueryArg {
  page?: number;
  pagesize?: number | string;
  search?: string;
  sortOrder?: string;
  order?: string;
  from?: string;
  to?: string;
}

const mapResultsQueryArg = (queryArg?: GetResultsQueryArg): GetPerformanceResultsApiArg => ({
  page: queryArg?.page,
  pagesize: queryArg?.pagesize !== undefined ? String(queryArg.pagesize) : undefined,
  search: queryArg?.search,
  order: queryArg?.order || queryArg?.sortOrder,
  from: queryArg?.from,
  to: queryArg?.to,
});

export const useGetResultsQuery = (
  queryArg?: GetResultsQueryArg,
  options?: Parameters<typeof useSchemasGetPerformanceResultsQuery>[1],
) => useSchemasGetPerformanceResultsQuery(mapResultsQueryArg(queryArg), options);

export const useLazyGetResultsQuery = (
  options?: Parameters<typeof useSchemasLazyGetPerformanceResultsQuery>[0],
) => {
  const [trigger, result, lastPromiseInfo] = useSchemasLazyGetPerformanceResultsQuery(options);
  const wrappedTrigger = useCallback(
    (queryArg?: GetResultsQueryArg, preferCacheValue?: boolean) =>
      trigger(mapResultsQueryArg(queryArg), preferCacheValue),
    [trigger],
  );

  return [wrappedTrigger, result, lastPromiseInfo] as const;
};

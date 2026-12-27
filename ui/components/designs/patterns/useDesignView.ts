import { useCallback } from 'react';
import { useRouter } from 'next/router';

type DesignView = 'grid' | 'table';

/** Keep the displayed view in sync with the URL, including browser history. */
export function useDesignView() {
  const router = useRouter();
  const viewType: DesignView = router.query.view === 'table' ? 'table' : 'grid';

  const setViewType = useCallback(
    (view: DesignView) => {
      if (router.query.view === view) return;

      const query: typeof router.query = { ...router.query, view };
      // Preserve the existing behavior of clearing search and page when switching to grid.
      if (view === 'grid') {
        delete query.des_q;
        delete query.des_page;
      }

      router.push({ pathname: router.pathname, query }, undefined, {
        shallow: true,
        scroll: false,
      });
    },
    [router],
  );

  return { viewType, setViewType };
}

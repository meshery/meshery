import { useCallback, useRef, useState } from 'react';
import type { DesignEdit, DesignEdits } from '../../../types/patterns';

/**
 * Holds the unsaved card edits of the designs page, by design id. The cards come
 * and go with search, paging and the table view, so they cannot keep them.
 */
export function useDesignEdits(): DesignEdits {
  const [edits, setEdits] = useState<Record<string, DesignEdit>>({});
  const counter = useRef(0);

  const updateEdit = useCallback<DesignEdits['updateEdit']>((id, update) => {
    setEdits((all) => {
      const next = update(all[id]);
      if (next === all[id]) return all;
      if (next) return { ...all, [id]: next };
      const { [id]: _dropped, ...rest } = all;
      return rest;
    });
  }, []);

  // One count for the page, so that a card shown again cannot reuse a number.
  const nextNumber = useCallback(() => ++counter.current, []);

  return { edits, updateEdit, nextNumber };
}

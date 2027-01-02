import { useCallback, useEffect, useRef } from 'react';

export type DesignCopy = {
  id?: string | undefined;
  updatedAt?: string | undefined;
  /** Settles when the last save made from this copy has answered. */
  pending?: Promise<unknown> | undefined;
};

/**
 * Keeps the `updatedAt` of the design copy an editor works on, and hands it to
 * each save as `expectedUpdatedAt`. The server then refuses the save when the
 * stored design has changed since, instead of overwriting it.
 *
 * Saves run one at a time, and each takes the time the previous one returned, so
 * an editor that stays open is not refused because of its own saves. A save keeps
 * to the copy it was made from, so one still waiting when another copy is loaded
 * is refused by the server instead of overwriting it.
 *
 * @param design         the copy the editor shows; a refreshed copy is followed
 * @param hasUnsavedEdit keeps the time the edit started from while it is unsaved
 */
export function useGuardedDesignSave(design?: DesignCopy | null, hasUnsavedEdit = false) {
  // Replaced, not changed, when another copy is loaded.
  const current = useRef<DesignCopy>({ id: design?.id, updatedAt: design?.updatedAt });
  const lastSave = useRef<Promise<unknown> | null>(null);

  useEffect(() => {
    const copy = current.current;
    if (!hasUnsavedEdit && (copy.id !== design?.id || copy.updatedAt !== design?.updatedAt)) {
      current.current = { id: design?.id, updatedAt: design?.updatedAt };
    }
  }, [design?.id, design?.updatedAt, hasUnsavedEdit]);

  /** For an editor that loads its design itself. */
  const startFrom = useCallback((loaded?: DesignCopy) => {
    current.current = { id: loaded?.id, updatedAt: loaded?.updatedAt };
  }, []);

  /** The copy saves are made from, for `resume` when the editor is shown again. */
  const copy = useCallback(() => current.current, []);
  /** Goes back to a held copy. The next save waits for one still running on it. */
  const resume = useCallback((held: DesignCopy) => {
    current.current = held;
    if (held.pending) lastSave.current = held.pending;
  }, []);

  const guardedSave = useCallback(
    <T>(save: (expectedUpdatedAt?: string) => Promise<T> | T): Promise<T> => {
      const copy = current.current;
      const run = async () => {
        const sent = copy.updatedAt;
        const saved = await save(sent);
        const savedAt = (saved as DesignCopy | undefined)?.updatedAt;
        if (savedAt) {
          copy.updatedAt = savedAt;
          // The same copy may have been loaded again while the save was running.
          const shown = current.current;
          if (shown.id === copy.id && shown.updatedAt === sent) shown.updatedAt = savedAt;
        }
        return saved;
      };
      const result = lastSave.current ? lastSave.current.then(run) : run();
      const settled: Promise<unknown> = result
        .catch(() => undefined)
        .then(() => {
          if (lastSave.current === settled) lastSave.current = null;
          if (copy.pending === settled) copy.pending = undefined;
        });
      lastSave.current = settled;
      copy.pending = settled;
      return result;
    },
    [],
  );

  return { guardedSave, startFrom, copy, resume };
}

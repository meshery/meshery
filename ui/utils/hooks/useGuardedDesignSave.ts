import { useCallback, useEffect, useRef } from 'react';

type DesignCopy = { id?: string | undefined; updatedAt?: string | undefined };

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
  const current = useRef({ updatedAt: design?.updatedAt });
  const lastSave = useRef<Promise<unknown> | null>(null);

  useEffect(() => {
    if (!hasUnsavedEdit && current.current.updatedAt !== design?.updatedAt) {
      current.current = { updatedAt: design?.updatedAt };
    }
  }, [design?.id, design?.updatedAt, hasUnsavedEdit]);

  /** For an editor that loads its design itself. */
  const startFrom = useCallback((updatedAt?: string) => {
    current.current = { updatedAt };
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
          if (current.current.updatedAt === sent) current.current.updatedAt = savedAt;
        }
        return saved;
      };
      const result = lastSave.current ? lastSave.current.then(run) : run();
      const settled: Promise<unknown> = result
        .catch(() => undefined)
        .then(() => {
          if (lastSave.current === settled) lastSave.current = null;
        });
      lastSave.current = settled;
      return result;
    },
    [],
  );

  return { guardedSave, startFrom };
}

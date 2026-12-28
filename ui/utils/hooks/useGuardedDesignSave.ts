import { useCallback, useEffect, useRef } from 'react';

type DesignCopy = { id?: string | undefined; updatedAt?: string | undefined };

/**
 * Keeps the `updatedAt` of the design copy an editor works on, and hands it to
 * each save as `expectedUpdatedAt`. The server then refuses the save when the
 * stored design has changed since, instead of overwriting it.
 *
 * Saves run one at a time, and each takes the time the previous one returned, so
 * an editor that stays open is not refused because of its own saves.
 *
 * @param design         the copy the editor shows; a refreshed copy is followed
 * @param hasUnsavedEdit keeps the time the edit started from while it is unsaved
 */
export function useGuardedDesignSave(design?: DesignCopy | null, hasUnsavedEdit = false) {
  const copyUpdatedAt = useRef(design?.updatedAt);
  const lastSave = useRef<Promise<unknown> | null>(null);

  useEffect(() => {
    if (!hasUnsavedEdit) copyUpdatedAt.current = design?.updatedAt;
  }, [design?.id, design?.updatedAt, hasUnsavedEdit]);

  /** For an editor that loads its design itself. */
  const startFrom = useCallback((updatedAt?: string) => {
    copyUpdatedAt.current = updatedAt;
  }, []);

  const guardedSave = useCallback(
    <T>(save: (expectedUpdatedAt?: string) => Promise<T> | T): Promise<T> => {
      const run = async () => {
        const sent = copyUpdatedAt.current;
        const saved = await save(sent);
        const savedAt = (saved as DesignCopy | undefined)?.updatedAt;
        // Another copy may have been loaded while the save was running.
        if (savedAt && copyUpdatedAt.current === sent) copyUpdatedAt.current = savedAt;
        return saved;
      };
      const current = lastSave.current ? lastSave.current.then(run) : run();
      const settled: Promise<unknown> = current
        .catch(() => undefined)
        .then(() => {
          if (lastSave.current === settled) lastSave.current = null;
        });
      lastSave.current = settled;
      return current;
    },
    [],
  );

  return { guardedSave, startFrom };
}

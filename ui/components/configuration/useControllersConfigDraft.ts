import { useEffect, useRef, useState } from 'react';
import { EVENT_TYPES } from 'lib/event-types';
import { formatApiErrorWithContext } from '@/utils/helpers/meshkitError';
import { useNotification } from '@/utils/hooks/useNotification';
import type { ControllersConfigDoc, VersionedControllersConfigDoc } from './ControllersConfigForm';

const stripTrailingPeriod = (text: string) => text.replace(/\.$/, '');

/** Drops the server-stamped schemaVersion, which is not part of the editable document. */
export const stripSchemaVersion = (
  doc?: VersionedControllersConfigDoc | null,
): ControllersConfigDoc => {
  if (!doc) return {};
  const rest: VersionedControllersConfigDoc = { ...doc };
  delete rest.schemaVersion;
  return rest;
};

type ControllersConfigDraftMessages = {
  /** Notified once per failed load of the persisted document. */
  loadError: string;
  /** Notified when the save request fails; the server error reason is appended to the message. */
  saveError: string;
  /** Notified after the document is persisted. */
  saveSuccess: string;
};

export type UseControllersConfigDraftOptions = {
  /** True once the query has resolved; the draft is seeded from `source` while clean. */
  isLoaded: boolean;
  /** The persisted document the draft is seeded from. */
  source: VersionedControllersConfigDoc | null | undefined;
  /** The query error, if the document failed to load. */
  loadError?: unknown;
  /** Persists the draft. Must reject on failure (i.e. pass the unwrapped mutation). */
  save: (body: ControllersConfigDoc) => Promise<unknown>;
  messages: ControllersConfigDraftMessages;
  /** Invoked after a successful save, e.g. to close the editor. */
  onSaved?: () => void;
};

export type ControllersConfigDraft = {
  /** The document currently being edited. */
  draft: ControllersConfigDoc;
  /** True once the draft has diverged from the persisted document. */
  dirty: boolean;
  /** Accepts an edited document from ControllersConfigForm. */
  onChange: (next: ControllersConfigDoc) => void;
  /** Resets the draft back to the persisted document. */
  discard: () => void;
  /** Persists the draft and notifies the outcome. Never rejects. */
  save: () => Promise<void>;
};

/**
 * The editing shell shared by the two controllers-configuration editors (the
 * Settings tab's server-wide defaults and the per-connection override modal):
 * seed a local draft from the persisted document, track dirtiness, save,
 * notify, discard. Both editors go through this hook so the two cannot drift
 * apart in their save, discard or error-reporting behaviour.
 */
export const useControllersConfigDraft = ({
  isLoaded,
  source,
  loadError,
  save,
  messages,
  onSaved,
}: UseControllersConfigDraftOptions): ControllersConfigDraft => {
  const { notify } = useNotification();
  const [draft, setDraft] = useState<ControllersConfigDoc>({});
  const [dirty, setDirty] = useState(false);

  // `dirty` as of the latest edit, readable from the seeding effect and from a
  // save that resolves after newer edits; state alone would be a render behind.
  const dirtyRef = useRef(false);
  // Bumped on every edit, so a save can tell whether the draft changed while
  // its request was pending.
  const editCount = useRef(0);

  // Seed the draft from the persisted document when that document arrives or
  // changes - never merely because `dirty` went false.
  //
  // Depending on `dirty` re-seeded the draft the moment a save completed, while
  // the query cache could still be holding the pre-save response until its
  // invalidation and refetch landed. The editor visibly snapped back to stale
  // values for that window, immediately after telling the user the save had
  // succeeded. Keying on the source reference alone means a save updates the
  // draft only when the refreshed document actually arrives.
  //
  // The form is editable again as soon as the save resolves, before that
  // refetch lands. An edit made in between is newer than the refetched
  // document, so a dirty draft is kept rather than overwritten; Discard still
  // resets it to the latest persisted document.
  const seededFrom = useRef<VersionedControllersConfigDoc | null | undefined>(undefined);
  useEffect(() => {
    if (!isLoaded) return;
    if (seededFrom.current === source) return;
    seededFrom.current = source;
    if (dirtyRef.current) return;
    setDraft(stripSchemaVersion(source));
  }, [isLoaded, source]);

  // Notify once per load failure rather than on every render.
  const lastNotifiedLoadErrorRef = useRef<unknown>(null);
  useEffect(() => {
    if (loadError) {
      if (lastNotifiedLoadErrorRef.current !== loadError) {
        lastNotifiedLoadErrorRef.current = loadError;
        notify({
          message: formatApiErrorWithContext(loadError, stripTrailingPeriod(messages.loadError)),
          event_type: EVENT_TYPES.ERROR,
        });
      }
    } else if (isLoaded) {
      lastNotifiedLoadErrorRef.current = null;
    }
  }, [loadError, isLoaded, messages.loadError, notify]);

  return {
    draft,
    dirty,
    onChange: (next) => {
      editCount.current += 1;
      dirtyRef.current = true;
      setDraft(next);
      setDirty(true);
    },
    discard: () => {
      dirtyRef.current = false;
      setDraft(stripSchemaVersion(source));
      setDirty(false);
    },
    save: async () => {
      const editsAtSave = editCount.current;
      try {
        await save(draft);
        // Edits made while the request was pending were not saved.
        if (editCount.current === editsAtSave) {
          dirtyRef.current = false;
          setDirty(false);
        }
        notify({ message: messages.saveSuccess, event_type: EVENT_TYPES.SUCCESS });
        onSaved?.();
      } catch (err) {
        notify({
          message: formatApiErrorWithContext(err, stripTrailingPeriod(messages.saveError)),
          event_type: EVENT_TYPES.ERROR,
        });
      }
    },
  };
};

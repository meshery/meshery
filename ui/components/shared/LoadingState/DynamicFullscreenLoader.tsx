import React, { useEffect, useRef } from 'react';

type Loader = {
  show?: () => void;
  hide?: () => void;
  setMessage?: (message: string) => void;
  resetMessage?: () => void;
};

declare global {
  interface Window {
    Loader?: Loader;
  }
}

type DynamicFullScreenLoaderProps = {
  children: React.ReactNode;
  isLoading: boolean;
  message?: string;
};

type LoaderEntry = {
  message?: string;
};

// Track active entries per Loader instance so overlapping/nested mounts
// (e.g. _app.tsx, LoadSessionGuard, NavigatorExtension, extension page) do not
// hide or reset the shared window.Loader while another instance is still loading,
// and restore the most recently applied active message when a sibling finishes.
const activeLoaderEntries = new WeakMap<Loader, Set<LoaderEntry>>();

const applyLoaderMessage = (loader: Loader, message?: string) => {
  if (message) {
    loader.setMessage?.(message);
  } else {
    loader.resetMessage?.();
  }
};

const releaseLoader = (loader: Loader, entry: LoaderEntry) => {
  const entries = activeLoaderEntries.get(loader);
  if (!entries) {
    loader.resetMessage?.();
    loader.hide?.();
    return;
  }

  entries.delete(entry);
  if (entries.size === 0) {
    activeLoaderEntries.delete(loader);
    loader.resetMessage?.();
    loader.hide?.();
    return;
  }

  const remaining = Array.from(entries);
  applyLoaderMessage(loader, remaining[remaining.length - 1]?.message);
};

export const DynamicFullScreenLoader = ({
  children,
  isLoading,
  message,
}: DynamicFullScreenLoaderProps) => {
  const entryRef = useRef<LoaderEntry>({});
  const activeLoaderRef = useRef<Loader | null>(null);

  useEffect(() => {
    const loader = window.Loader;
    if (!loader) {
      if (activeLoaderRef.current) {
        const previousLoader = activeLoaderRef.current;
        activeLoaderRef.current = null;
        releaseLoader(previousLoader, entryRef.current);
      }
      return;
    }

    if (isLoading) {
      entryRef.current.message = message;
      if (activeLoaderRef.current && activeLoaderRef.current !== loader) {
        releaseLoader(activeLoaderRef.current, entryRef.current);
      }
      let entries = activeLoaderEntries.get(loader);
      if (!entries) {
        entries = new Set();
        activeLoaderEntries.set(loader, entries);
      }
      // Re-insert so Set order reflects the most recently applied message.
      entries.delete(entryRef.current);
      entries.add(entryRef.current);
      activeLoaderRef.current = loader;
      loader.show?.();
      applyLoaderMessage(loader, message);
      return;
    }

    if (activeLoaderRef.current) {
      const activeLoader = activeLoaderRef.current;
      activeLoaderRef.current = null;
      releaseLoader(activeLoader, entryRef.current);
      if (activeLoader !== loader && !activeLoaderEntries.has(loader)) {
        loader.resetMessage?.();
        loader.hide?.();
      }
      return;
    }

    if (!activeLoaderEntries.has(loader)) {
      loader.resetMessage?.();
      loader.hide?.();
    }
  }, [isLoading, message]);

  useEffect(() => {
    return () => {
      const loader = activeLoaderRef.current;
      if (!loader) {
        return;
      }
      activeLoaderRef.current = null;
      releaseLoader(loader, entryRef.current);
    };
  }, []);

  if (!isLoading) return children;

  return null;
};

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

// Track active references per Loader instance so overlapping/nested mounts
// (e.g. _app.tsx, AbilityProvider, NavigatorExtension, extension page) do not
// hide or reset the shared window.Loader while another instance is still loading.
const activeLoaderCounts = new WeakMap<Loader, number>();

const releaseLoader = (loader: Loader) => {
  const nextCount = Math.max(0, (activeLoaderCounts.get(loader) ?? 0) - 1);
  if (nextCount === 0) {
    activeLoaderCounts.delete(loader);
    loader.resetMessage?.();
    loader.hide?.();
    return;
  }
  activeLoaderCounts.set(loader, nextCount);
};

export const DynamicFullScreenLoader = ({
  children,
  isLoading,
  message,
}: DynamicFullScreenLoaderProps) => {
  const activeLoaderRef = useRef<Loader | null>(null);

  useEffect(() => {
    const loader = window.Loader;
    const previousLoader = activeLoaderRef.current;

    if (!loader) {
      if (previousLoader) {
        activeLoaderRef.current = null;
        releaseLoader(previousLoader);
      }
      return;
    }

    if (isLoading) {
      if (previousLoader !== loader) {
        if (previousLoader) {
          releaseLoader(previousLoader);
        }
        activeLoaderCounts.set(loader, (activeLoaderCounts.get(loader) ?? 0) + 1);
        activeLoaderRef.current = loader;
      }
      loader.show?.();
      if (message) {
        loader.setMessage?.(message);
      } else {
        loader.resetMessage?.();
      }
      return;
    }

    if (previousLoader) {
      activeLoaderRef.current = null;
      releaseLoader(previousLoader);
      if (previousLoader !== loader && (activeLoaderCounts.get(loader) ?? 0) === 0) {
        loader.resetMessage?.();
        loader.hide?.();
      }
      return;
    }

    if ((activeLoaderCounts.get(loader) ?? 0) === 0) {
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
      releaseLoader(loader);
    };
  }, []);

  if (!isLoading) return children;

  return null;
};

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

export const DynamicFullScreenLoader = ({
  children,
  isLoading,
  message,
}: DynamicFullScreenLoaderProps) => {
  const activeLoaderRef = useRef<Loader | null>(null);

  useEffect(() => {
    const loader = window.Loader;
    if (!loader) {
      activeLoaderRef.current = null;
      return;
    }

    if (isLoading) {
      loader.show?.();
      activeLoaderRef.current = loader;
      if (message) {
        loader.setMessage?.(message);
      } else {
        loader.resetMessage?.();
      }
      return;
    }

    activeLoaderRef.current = null;
    loader.resetMessage?.();
    loader.hide?.();
  }, [isLoading, message]);

  useEffect(() => {
    return () => {
      const loader = activeLoaderRef.current;
      if (!loader) {
        return;
      }
      activeLoaderRef.current = null;
      loader.resetMessage?.();
      loader.hide?.();
    };
  }, []);

  if (!isLoading) return children;

  return null;
};

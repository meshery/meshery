import { useCallback, useEffect, useRef } from 'react';

/**
 * Returns a function that reports whether the calling component is still
 * mounted. Check it after an `await` to skip state updates, notifications or
 * follow-up requests once the component has gone away.
 */
export function useIsMounted(): () => boolean {
  const mountedRef = useRef(true);

  useEffect(() => {
    // Set again on mount, not only in useRef: React StrictMode runs this
    // effect's cleanup and then the effect a second time in development,
    // which would otherwise leave the ref false for the component's life.
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  return useCallback(() => mountedRef.current, []);
}

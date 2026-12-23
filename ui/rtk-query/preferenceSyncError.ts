const PREFERENCE_SAVED_LOCALLY_ERROR =
  'preference saved locally but remote synchronization was not queued';

export const isPreferenceSavedLocallyError = (error: unknown): boolean => {
  const candidate =
    typeof error === 'object' && error !== null && 'error' in error
      ? (error as { error: unknown }).error
      : error;

  if (typeof candidate !== 'object' || candidate === null || !('status' in candidate)) {
    return false;
  }

  const response = candidate as { status: unknown; data?: unknown };
  if (response.status !== 503 || typeof response.data !== 'object' || response.data === null) {
    return false;
  }

  const data = response.data as { longDescription?: unknown };

  return (
    Array.isArray(data.longDescription) &&
    data.longDescription.some(
      (entry) => typeof entry === 'string' && entry.includes(PREFERENCE_SAVED_LOCALLY_ERROR),
    )
  );
};

export const PREFERENCE_SAVED_LOCALLY_WARNING =
  'Your preference was saved locally, but remote synchronization was not queued.';

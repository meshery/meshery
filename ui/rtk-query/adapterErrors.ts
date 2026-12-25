// MeshKit code of ErrAdapterExists in server/handlers/error.go.
export const ADAPTER_ALREADY_CONNECTED_CODE = 'meshery-server-1539';

// isAdapterAlreadyConnectedError reports whether a failed POST /api/system/adapter/manage
// was rejected because the submitted address is already connected (409 + ErrAdapterExists).
export const isAdapterAlreadyConnectedError = (error: unknown): boolean => {
  const candidate =
    typeof error === 'object' && error !== null && 'error' in error
      ? (error as { error: unknown }).error
      : error;

  if (typeof candidate !== 'object' || candidate === null || !('status' in candidate)) {
    return false;
  }

  const response = candidate as { status: unknown; data?: unknown };
  if (response.status !== 409 || typeof response.data !== 'object' || response.data === null) {
    return false;
  }

  return (response.data as { code?: unknown }).code === ADAPTER_ALREADY_CONNECTED_CODE;
};

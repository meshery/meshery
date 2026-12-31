import { useCallback } from 'react';
import {
  useAddConnectionToEnvironmentMutation,
  useRemoveConnectionFromEnvironmentMutation,
  useSaveEnvironmentMutation,
} from '../../rtk-query/environments';
import { useUpdateConnectionByIdMutation } from '@/rtk-query/connection';
import { useNotification } from '../../utils/hooks/useNotification';
import { EVENT_TYPES } from '../../lib/event-types';
import { ACTION_TYPES, getErrorMessage } from './ConnectionTable.constants';
import type { ConnectionRow } from './ConnectionTable.types';
import { CoreConnectionKinds } from '../../utils/Enum';

type UseConnectionActionsArgs = {
  organizationId?: string;
};

export const useConnectionActions = ({ organizationId }: UseConnectionActionsArgs) => {
  const { notify } = useNotification();
  const [updateConnectionByIdMutator] = useUpdateConnectionByIdMutation();
  const [addConnectionToEnvironmentMutator] = useAddConnectionToEnvironmentMutation();
  const [removeConnectionFromEnvMutator] = useRemoveConnectionFromEnvironmentMutation();
  const [saveEnvironmentMutator] = useSaveEnvironmentMutation();

  const addConnectionToEnvironment = useCallback(
    async (
      environmentId: string,
      environmentName: string,
      connectionId: string,
      connectionName: string,
    ) => {
      try {
        await addConnectionToEnvironmentMutator({ environmentId, connectionId }).unwrap();
        notify({
          message: `Connection: ${connectionName} assigned to environment: ${environmentName}`,
          event_type: EVENT_TYPES.SUCCESS,
        });
      } catch (error) {
        notify({
          message: `${ACTION_TYPES.UPDATE_CONNECTION.error_msg}: ${getErrorMessage(error)}`,
          event_type: EVENT_TYPES.ERROR,
          details: String(error),
        });
      }
    },
    [addConnectionToEnvironmentMutator, notify],
  );

  const removeConnectionFromEnvironment = useCallback(
    async (
      environmentId: string,
      environmentName: string,
      connectionId: string,
      connectionName: string,
    ) => {
      try {
        await removeConnectionFromEnvMutator({ environmentId, connectionId }).unwrap();
        notify({
          message: `Connection: ${connectionName} removed from environment: ${environmentName}`,
          event_type: EVENT_TYPES.SUCCESS,
        });
      } catch (error) {
        notify({
          message: `${ACTION_TYPES.UPDATE_CONNECTION.error_msg}: ${getErrorMessage(error)}`,
          event_type: EVENT_TYPES.ERROR,
          details: String(error),
        });
      }
    },
    [notify, removeConnectionFromEnvMutator],
  );

  const saveEnvironment = useCallback(
    async (connectionId: string, connectionName: string, environmentName: string) => {
      try {
        const response = await saveEnvironmentMutator({
          body: {
            name: environmentName,
            organizationId,
          },
        }).unwrap();

        notify({
          message: `Environment "${response.name}" created`,
          event_type: EVENT_TYPES.SUCCESS,
        });

        await addConnectionToEnvironment(response.id, response.name, connectionId, connectionName);
      } catch (error) {
        notify({
          message: `${ACTION_TYPES.WorkspaceManagementCreateEnvironment.error_msg}: ${getErrorMessage(error)}`,
          event_type: EVENT_TYPES.ERROR,
          details: String(error),
        });
      }
    },
    [addConnectionToEnvironment, notify, organizationId, saveEnvironmentMutator],
  );

  const updateConnectionStatus = useCallback(
    async (connectionId: string, newStatus: string) => {
      try {
        await updateConnectionByIdMutator({
          connectionId,
          body: { status: newStatus },
        }).unwrap();

        notify({
          message: `Connection status updated`,
          event_type: EVENT_TYPES.SUCCESS,
        });
      } catch (error) {
        notify({
          message: `${ACTION_TYPES.UPDATE_CONNECTION.error_msg}: ${getErrorMessage(error)}`,
          event_type: EVENT_TYPES.ERROR,
          details: String(error),
        });
      }
    },
    [notify, updateConnectionByIdMutator],
  );

  // Resolves to whether the rename saved. A Kubernetes connection shows metadata.name, as its
  // Configure dialog (kubernetesSettings.tsx) edits it, while search and sorting use name, so both
  // change. No status is sent: the server keeps the stored one without running the state machine.
  const renameConnection = useCallback(
    async (connection: ConnectionRow, newName: string): Promise<boolean> => {
      const name = newName.trim();
      const body =
        connection.kind === CoreConnectionKinds.kubernetes
          ? { name, metadata: { ...connection.metadata, name } }
          : { name };
      try {
        await updateConnectionByIdMutator({ connectionId: connection.id, body }).unwrap();
        notify({
          message: `Connection renamed to "${name}"`,
          event_type: EVENT_TYPES.SUCCESS,
        });
        return true;
      } catch (error) {
        notify({
          message: `${ACTION_TYPES.UPDATE_CONNECTION.error_msg}: ${getErrorMessage(error)}`,
          event_type: EVENT_TYPES.ERROR,
          details: String(error),
        });
        return false;
      }
    },
    [notify, updateConnectionByIdMutator],
  );

  return {
    notify,
    updateConnectionByIdMutator,
    addConnectionToEnvironment,
    removeConnectionFromEnvironment,
    saveEnvironment,
    updateConnectionStatus,
    renameConnection,
  };
};

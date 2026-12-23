import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Typography, useHasPermission } from '@sistent/sistent';
import { Modal } from '@/components/shared/Modal';
import { ModalButtonPrimary, ModalButtonSecondary } from '@sistent/sistent';
import {
  useGetConnectionControllersConfigQuery,
  useUpdateConnectionControllersConfigMutation,
} from '@meshery/schemas/mesheryApi';
import { Keys } from '@meshery/schemas/permissions';
import ControllersConfigForm, {
  BUILT_IN_CONTROLLERS_CONFIG,
} from '@/components/configuration/ControllersConfigForm';
import { useControllersConfigDraft } from '@/components/configuration/useControllersConfigDraft';
import { connectionDeploymentMode } from '@/components/configuration/deploymentMode';
import { useLazyGetOperatorStatusQuery } from '@/rtk-query/connection';
import { useNotification } from '@/utils/hooks/useNotification';
import { EVENT_TYPES } from 'lib/event-types';
import changeOperatorState from '@/graphql/mutations/OperatorStatusMutation';
import OperatorReenableBanner from './OperatorReenableBanner';
import { isOperatorDeployed } from './operatorContextId';
import { getErrorMessage } from './ConnectionTable.constants';

type ConnectionControllersConfigModalProps = {
  isOpen: boolean;
  onClose: () => void;
  connectionId: string;
  connectionName?: string;
  /**
   * Kubernetes context id (`K8sContext.ID`) for this connection, resolved
   * from the connection's metadata by the caller. `changeOperatorStatus`
   * is keyed on the context id, not the connection id; when omitted the
   * connection id is used, which the server resolves to its linked
   * context.
   */
  contextId?: string;
};

// The `changeOperatorStatus` mutation only accepts the request; the Helm
// install runs asynchronously server-side. Poll the operator-status
// endpoint until it reports the operator present, so the banner above
// disappears on its own instead of needing a manual reopen.
const OPERATOR_REENABLE_POLL_INTERVAL_MS = 1500;
const OPERATOR_REENABLE_POLL_ATTEMPTS = 6;

const sleep = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms));

/**
 * Per-connection override editor for the Meshery Operator, MeshSync, and
 * Broker configuration. Shows, per field, whether the effective value is an
 * override, the server-wide default, or the built-in default; fields left on
 * Inherit follow the server-wide defaults from Settings.
 *
 * When the Meshery Operator is not deployed on this connection's cluster
 * (for example after an explicit removal), an operator re-enable banner is
 * shown above the form: the mutation the server already honours to undo a
 * removal, with a confirmation that states the install is cluster-wide.
 */
export default function ConnectionControllersConfigModal({
  isOpen,
  onClose,
  connectionId,
  connectionName,
  contextId,
}: ConnectionControllersConfigModalProps) {
  const { data, isLoading, error } = useGetConnectionControllersConfigQuery(
    { connectionId },
    { skip: !isOpen || !connectionId },
  );
  const [updateOverride, { isLoading: isSaving }] = useUpdateConnectionControllersConfigMutation();
  const { draft, dirty, onChange, discard, save } = useControllersConfigDraft({
    isLoaded: Boolean(data),
    source: data?.override,
    loadError: error,
    save: (body) =>
      updateOverride({
        connectionId,
        mesheryControllersConfigurationMesheryControllersConfigPayload: body,
      }).unwrap(),
    messages: {
      loadError: 'Failed to load the controllers configuration for this connection.',
      saveError: 'Failed to apply the controllers configuration override.',
      saveSuccess: `Controllers configuration applied to ${connectionName || 'connection'}.`,
    },
    onSaved: onClose,
  });

  // Meshery Operator manages MeshSync and Meshery Broker, so the mode this
  // connection resolves to decides which settings can reach the cluster at all.
  // It follows the draft, not just the persisted state: switching the mode
  // select brings the dependent sections to life (or puts them to sleep)
  // before the save rather than after it.
  const deploymentMode = connectionDeploymentMode({
    draft,
    persistedOverride: data?.override,
    serverDefault: data?.default,
    serverEffective: data?.effective,
  });

  const { notify } = useNotification();
  const canManageControllers = useHasPermission(Keys.LifecycleManagementEditConnection);
  const [triggerOperatorStatus] = useLazyGetOperatorStatusQuery();
  const [operatorStatus, setOperatorStatus] = useState<string | null>(null);
  const [isReenabling, setIsReenabling] = useState(false);
  // Guards against a second click (or a confirm retry) starting a second
  // install while one is already in flight.
  const reenableInFlight = useRef(false);

  const fetchOperatorStatus = useCallback(
    async (targetConnectionId: string): Promise<string | null> => {
      try {
        const result = await triggerOperatorStatus(targetConnectionId).unwrap();
        const status = typeof result?.status === 'string' ? result.status : null;
        setOperatorStatus(status);
        return status;
      } catch {
        // A failed status read must not tear down the editor: the banner
        // simply stays hidden until a read succeeds.
        return null;
      }
    },
    [triggerOperatorStatus],
  );

  // Load the operator status whenever the dialog opens for a connection.
  // Reset first so a previous connection's status never flashes while the
  // new one loads.
  useEffect(() => {
    if (!isOpen || !connectionId) {
      setOperatorStatus(null);
      return;
    }
    setOperatorStatus(null);
    // A stale read resolving after the dialog closed or the connection
    // changed only overwrites the state with an equally stale value; the
    // next effect run resets it again. Keep the call unconditional so the
    // status is always fresh for the currently open connection.
    void fetchOperatorStatus(connectionId);
  }, [isOpen, connectionId, fetchOperatorStatus]);

  const handleReenableOperator = useCallback(async () => {
    if (reenableInFlight.current || !connectionId) return;
    reenableInFlight.current = true;
    setIsReenabling(true);
    try {
      await changeOperatorState({
        status: 'ENABLED',
        contextID: contextId || connectionId,
      });

      // The install is asynchronous: poll until the status endpoint
      // reports the operator present. If the install takes longer than
      // the poll window, leave the banner in place (the status is still
      // not-deployed) so the user can see the state has not changed.
      let deployed = false;
      for (let attempt = 0; attempt < OPERATOR_REENABLE_POLL_ATTEMPTS; attempt += 1) {
        await sleep(OPERATOR_REENABLE_POLL_INTERVAL_MS);
        const status = await fetchOperatorStatus(connectionId);
        if (isOperatorDeployed(status)) {
          deployed = true;
          break;
        }
      }

      if (deployed) {
        notify({
          message: `Meshery Operator is installed again on the cluster for ${connectionName || 'this connection'}.`,
          event_type: EVENT_TYPES.SUCCESS,
        });
      } else {
        notify({
          message:
            'Meshery Operator installation requested. It is still installing; the operator is cluster-scoped, so this installs it for every connection to this cluster.',
          event_type: EVENT_TYPES.INFO,
        });
      }
    } catch (err) {
      notify({
        message: 'Failed to re-enable the Meshery Operator.',
        details: getErrorMessage(err, 'Unable to install the Meshery Operator on this cluster.'),
        event_type: EVENT_TYPES.ERROR,
      });
      // Re-read the status so a failed attempt that actually installed
      // something does not leave a stale not-deployed banner behind.
      await fetchOperatorStatus(connectionId);
    } finally {
      reenableInFlight.current = false;
      setIsReenabling(false);
    }
  }, [connectionId, contextId, connectionName, fetchOperatorStatus, notify]);

  // Only offer the re-enable for a persisted operator-mode connection: in
  // embedded mode there is no operator to install, and while the mode
  // select is unsaved the persisted state is what the cluster runs.
  const isOperatorMode = deploymentMode.mode === 'operator' && !deploymentMode.unsaved;

  return (
    <Modal
      isOpen={isOpen}
      onClose={onClose}
      title={`Operator, MeshSync & Broker Configuration${
        connectionName ? ` - ${connectionName}` : ''
      }`}
      size="lg"
      helpText="Absent fields inherit the server-wide defaults from Settings."
      actions={
        <>
          <ModalButtonSecondary onClick={onClose} disabled={isSaving}>
            Cancel
          </ModalButtonSecondary>
          <ModalButtonSecondary onClick={discard} disabled={!dirty || isSaving}>
            Discard changes
          </ModalButtonSecondary>
          <ModalButtonPrimary
            onClick={save}
            disabled={!dirty || isSaving}
            data-testid="connection-controllers-config-save"
          >
            Save &amp; Apply
          </ModalButtonPrimary>
        </>
      }
    >
      <Typography variant="body2" color="text.secondary" sx={{ marginBottom: '1.5rem' }}>
        Overrides apply to this connection only. Fields left on Inherit follow the server-wide
        defaults from Settings, then the controllers&apos; built-in defaults. Changes are applied to
        the cluster immediately; restart-required changes restart MeshSync automatically.
      </Typography>
      <OperatorReenableBanner
        connectionName={connectionName}
        operatorStatus={operatorStatus}
        isOperatorMode={isOperatorMode}
        canManage={canManageControllers}
        isReenabling={isReenabling}
        onReenable={handleReenableOperator}
      />
      <ControllersConfigForm
        value={draft}
        onChange={onChange}
        inheritedLayers={[data?.default, BUILT_IN_CONTROLLERS_CONFIG]}
        inheritLabel="Server default"
        showSourceIndicators
        deploymentMode={deploymentMode}
        disabled={isLoading || isSaving}
      />
    </Modal>
  );
}

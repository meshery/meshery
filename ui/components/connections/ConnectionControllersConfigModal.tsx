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
import {
  claimOperatorReenable,
  isOperatorReenablePending,
  releaseOperatorReenable,
} from './operatorReenablePending';
import { waitForOperatorInstall } from './operatorReenablePolling';
import { getErrorMessage } from './ConnectionTable.constants';

type ConnectionControllersConfigModalProps = {
  isOpen: boolean;
  onClose: () => void;
  connectionId: string;
  connectionName?: string;
  /**
   * Kubernetes context id (`K8sContext.ID`) for this connection, resolved
   * from the connection's metadata by the caller. `changeOperatorStatus`
   * matches `contextID` against `K8sContext.ID` only, so when this is
   * omitted the connection id is submitted as a last resort and the
   * resolver refuses it rather than misrouting the install to another
   * cluster; the failure surfaces through the normal error path.
   */
  contextId?: string;
  /**
   * Cluster identity for the duplicate-install guard
   * (`resolveOperatorPendingKey`): the physical cluster's
   * `kubernetesServerId` when known, else the context id, else the
   * connection id. Defaults to the mutation target when omitted.
   */
  pendingKey?: string;
};

// The `changeOperatorStatus` mutation only accepts the request; the Helm
// install runs asynchronously server-side. Poll the operator-status
// endpoint until the install settles, so the banner above disappears on
// its own instead of needing a manual reopen. The watcher outlives the
// poll window's first reads: it keeps going through DEPLOYING and
// inconclusive reads, and the pending guard (see
// operatorReenablePending) is only released when the install settles.
const OPERATOR_REENABLE_POLL_INTERVAL_MS = 1500;
const OPERATOR_REENABLE_POLL_ATTEMPTS = 30;
// Recovery budget after the primary window ends unconfirmed: the guard is
// held (not released) while a slower watcher keeps polling, so a user
// cannot start a duplicate install while the first may still be running.
// The budget is bounded — after it too, the claim is released and the
// next status read (or dialog reopen) decides whether a retry is safe.
const OPERATOR_REENABLE_RECOVERY_INTERVAL_MS = 10000;
const OPERATOR_REENABLE_RECOVERY_ATTEMPTS = 12;
// Raised after a failed install outcome (already notified) so the catch
// block can re-propagate it without notifying a second time.
const OPERATOR_INSTALL_FAILED = 'Meshery Operator installation failed';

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
  pendingKey,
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

  // The context the install is submitted for. The pending guard is keyed
  // separately (pendingKey, the physical cluster identity) so a second
  // connection to the same cluster — whose context id may differ — cannot
  // start a duplicate install while one is in flight.
  const reenableTargetKey = contextId || connectionId;
  const reenablePendingKey = pendingKey || reenableTargetKey;

  // Generation + identity guard for status reads. Every (re)open for a
  // connection bumps the generation; a read may only update state when
  // its generation is still current and its connection is still the open
  // one, so a slow read for connection A can never overwrite connection
  // B's status (or hide a banner B needs).
  const statusGenerationRef = useRef(0);
  const connectionIdRef = useRef(connectionId);
  connectionIdRef.current = connectionId;

  // Reads the operator status without touching state. The watcher and
  // the initial fetch both go through here; each decides for itself
  // whether the result may be applied.
  const readOperatorStatus = useCallback(
    async (targetConnectionId: string): Promise<string | null> => {
      try {
        const result = await triggerOperatorStatus(targetConnectionId).unwrap();
        return typeof result?.status === 'string' ? result.status : null;
      } catch {
        // A failed status read proves nothing about the operator; callers
        // treat it as inconclusive rather than as absence.
        return null;
      }
    },
    [triggerOperatorStatus],
  );

  const applyStatusIfCurrent = useCallback(
    (generation: number, targetConnectionId: string, status: string | null) => {
      if (
        generation === statusGenerationRef.current &&
        targetConnectionId === connectionIdRef.current
      ) {
        setOperatorStatus(status);
      }
    },
    [],
  );

  // Load the operator status whenever the dialog opens for a connection,
  // and adopt any pending re-enable already in flight for this target
  // (e.g. started before the dialog was closed) so its banner stays
  // disabled until that request settles.
  useEffect(() => {
    statusGenerationRef.current += 1;
    const generation = statusGenerationRef.current;
    setOperatorStatus(null);
    setIsReenabling(isOperatorReenablePending(reenablePendingKey));
    if (!isOpen || !connectionId) return;
    void readOperatorStatus(connectionId).then((status) =>
      applyStatusIfCurrent(generation, connectionId, status),
    );
  }, [isOpen, connectionId, reenablePendingKey, readOperatorStatus, applyStatusIfCurrent]);

  // Bounded recovery for an install whose primary watch ended
  // unconfirmed. The pending claim is deliberately NOT released when the
  // primary window expires: the Helm install may still be running
  // server-side, and releasing would let a second click start a duplicate
  // cluster-wide install. This watcher keeps polling on a slower cadence
  // until the install settles (installed/failed) or its own budget is
  // exhausted, and only then releases the claim. It runs outside React
  // effects, so closing the dialog does not cancel it; state application
  // stays generation-guarded.
  const recoverOperatorInstall = useCallback(
    async (
      targetKey: string,
      claim: NonNullable<ReturnType<typeof claimOperatorReenable>>,
      generation: number,
      targetConnectionId: string,
    ) => {
      try {
        const outcome = await waitForOperatorInstall(
          async () => {
            const status = await readOperatorStatus(targetConnectionId);
            applyStatusIfCurrent(generation, targetConnectionId, status);
            return status;
          },
          {
            intervalMs: OPERATOR_REENABLE_RECOVERY_INTERVAL_MS,
            maxAttempts: OPERATOR_REENABLE_RECOVERY_ATTEMPTS,
          },
        );
        if (outcome === 'installed') {
          notify({
            message: `Meshery Operator is installed again on the cluster for ${connectionName || 'this connection'}.`,
            event_type: EVENT_TYPES.SUCCESS,
          });
        } else if (outcome === 'failed') {
          notify({
            message:
              'Meshery Operator installation appears to have failed: the operator is not deployed again on this cluster.',
            details:
              'The operator is cluster-scoped, so this installs it for every connection to this cluster. Retry from the banner above.',
            event_type: EVENT_TYPES.ERROR,
          });
        }
        // Still unconfirmed after the recovery budget: nothing further to
        // report — the primary window already notified the user, and the
        // claim release below lets a fresh status read decide.
      } finally {
        releaseOperatorReenable(targetKey, claim);
        if (connectionIdRef.current === targetConnectionId) {
          setIsReenabling(false);
        }
      }
    },
    [readOperatorStatus, applyStatusIfCurrent, notify, connectionName],
  );

  const handleReenableOperator = useCallback(async () => {
    if (!connectionId) return;
    const claim = claimOperatorReenable(reenablePendingKey);
    if (!claim) return; // A request for this target is already in flight.
    setIsReenabling(true);
    const generation = statusGenerationRef.current;
    const targetConnectionId = connectionId;
    // Set when the unconfirmed path hands the claim to the recovery
    // watcher; the finally below must not release it in that case.
    let claimRetained = false;
    try {
      await changeOperatorState({
        status: 'ENABLED',
        contextID: reenableTargetKey,
      });

      // The install is asynchronous: watch it until it settles. The
      // watcher runs in this closure, so closing the dialog does not
      // cancel it; only its state application is generation-guarded.
      const outcome = await waitForOperatorInstall(
        async () => {
          const status = await readOperatorStatus(targetConnectionId);
          applyStatusIfCurrent(generation, targetConnectionId, status);
          return status;
        },
        {
          intervalMs: OPERATOR_REENABLE_POLL_INTERVAL_MS,
          maxAttempts: OPERATOR_REENABLE_POLL_ATTEMPTS,
        },
      );

      if (outcome === 'installed') {
        notify({
          // Operator status only: whether MeshSync and the Meshery Broker
          // recover is reported separately and must not be claimed here.
          message: `Meshery Operator is installed again on the cluster for ${connectionName || 'this connection'}.`,
          event_type: EVENT_TYPES.SUCCESS,
        });
      } else if (outcome === 'failed') {
        notify({
          message:
            'Meshery Operator installation appears to have failed: the operator is not deployed again on this cluster.',
          details:
            'The operator is cluster-scoped, so this installs it for every connection to this cluster. Retry from the banner above.',
          event_type: EVENT_TYPES.ERROR,
        });
        throw new Error(OPERATOR_INSTALL_FAILED);
      } else {
        notify({
          // Unverified, not "still installing": polling ended without a
          // settled state, so the UI has no evidence either way.
          message:
            'Meshery Operator installation was requested, but its status is not confirmed yet. The operator is cluster-scoped, so this installs it for every connection to this cluster. Reopen this dialog to check the current operator status.',
          event_type: EVENT_TYPES.INFO,
        });
        // Keep the duplicate-install guard held while the recovery
        // watcher settles the outcome (or its bounded budget expires).
        claimRetained = true;
        void recoverOperatorInstall(reenablePendingKey, claim, generation, targetConnectionId);
      }
    } catch (err) {
      if (err instanceof Error && err.message === OPERATOR_INSTALL_FAILED) {
        throw err;
      }
      notify({
        message: 'Failed to re-enable the Meshery Operator.',
        details: getErrorMessage(err, 'Unable to install the Meshery Operator on this cluster.'),
        event_type: EVENT_TYPES.ERROR,
      });
      // Re-read the status so a failed attempt that actually installed
      // something does not leave a stale not-deployed banner behind.
      const status = await readOperatorStatus(targetConnectionId);
      applyStatusIfCurrent(generation, targetConnectionId, status);
      // Propagate: the banner keeps its confirmation open on rejection
      // so the user can retry instead of the dialog closing on failure.
      throw err;
    } finally {
      if (!claimRetained) {
        releaseOperatorReenable(reenablePendingKey, claim);
        if (connectionIdRef.current === targetConnectionId) {
          setIsReenabling(false);
        }
      }
    }
  }, [
    connectionId,
    reenableTargetKey,
    reenablePendingKey,
    connectionName,
    readOperatorStatus,
    applyStatusIfCurrent,
    notify,
    recoverOperatorInstall,
  ]);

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

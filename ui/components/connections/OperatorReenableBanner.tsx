import React, { useState } from 'react';
import { Alert, Box, Button, Typography } from '@sistent/sistent';
import { ConfirmModal } from '@/components/shared/Modal';
import { isOperatorNotDeployed } from './operatorContextId';

export type OperatorReenableBannerProps = {
  /** Display name of the connection the banner was opened for, if known. */
  connectionName?: string;
  /** Latest operator status for the connection, as reported by the server. */
  operatorStatus?: string | null;
  /**
   * Whether the connection's persisted MeshSync mode is `operator`. In
   * embedded mode there is no in-cluster operator to install, so the
   * banner is not offered at all.
   */
  isOperatorMode: boolean;
  /** Whether the current user may edit this connection's controllers. */
  canManage: boolean;
  /** True while a `changeOperatorStatus` request is in flight. */
  isReenabling: boolean;
  /**
   * Installs the operator. Resolves once the request is accepted (the
   * install itself runs asynchronously server-side) and rejects on
   * failure; the caller notifies the outcome.
   */
  onReenable: () => Promise<void> | void;
};

/**
 * Offer to install the Meshery Operator again when it is not deployed on
 * the connection's cluster.
 *
 * The operator is cluster-scoped: one Helm release serves every
 * connection to the cluster, so this is deliberately worded as a cluster
 * install, not a per-connection toggle. The confirmation states that
 * blast radius before anything is installed.
 */
export default function OperatorReenableBanner({
  connectionName,
  operatorStatus,
  isOperatorMode,
  canManage,
  isReenabling,
  onReenable,
}: OperatorReenableBannerProps) {
  const [confirmOpen, setConfirmOpen] = useState(false);

  if (!isOperatorMode || !canManage || !isOperatorNotDeployed(operatorStatus)) {
    return null;
  }

  const handleConfirm = async () => {
    if (isReenabling) return;
    try {
      await onReenable();
      setConfirmOpen(false);
    } catch {
      // The caller has already notified the failure. Leave the dialog
      // open so the user can retry (or cancel) instead of having to
      // reopen the banner to try again.
    }
  };

  return (
    <>
      <Alert
        severity="warning"
        data-testid="operator-reenable-banner"
        sx={{ marginBottom: '1.5rem' }}
      >
        <Box sx={{ display: 'flex', flexWrap: 'wrap', alignItems: 'center', gap: 1.5 }}>
          <Typography variant="body2">
            The Meshery Operator is not deployed on this cluster. MeshSync and the Meshery Broker
            are unavailable until it is installed again.
          </Typography>
          <Button
            variant="contained"
            size="small"
            onClick={() => setConfirmOpen(true)}
            disabled={isReenabling}
            data-testid="operator-reenable-button"
            aria-label="Re-enable Meshery Operator"
          >
            {isReenabling ? 'Installing…' : 'Re-enable Meshery Operator'}
          </Button>
        </Box>
      </Alert>
      <ConfirmModal
        isOpen={confirmOpen}
        onClose={() => setConfirmOpen(false)}
        onConfirm={handleConfirm}
        title="Re-enable Meshery Operator"
        confirmText="Re-enable operator"
        isConfirmDisabled={isReenabling}
        message={
          <>
            <Typography variant="body2" sx={{ marginBottom: '0.75rem' }}>
              The Meshery Operator is installed once per cluster and is shared by every connection
              to that cluster. Re-enabling it{connectionName ? ` for ${connectionName}` : ''}{' '}
              installs the <code>meshery-operator</code> Helm release on the cluster again, for all
              connections to that cluster — not only this one.
            </Typography>
            <Typography variant="body2">
              Installing the operator is the prerequisite for MeshSync and the Meshery Broker on
              those connections; their status is shown separately and may take a moment to recover
              after the install. This does not change the controllers configuration above; it only
              installs the operator.
            </Typography>
          </>
        }
      />
    </>
  );
}

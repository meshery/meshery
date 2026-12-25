import React from 'react';
import { Modal } from '@sistent/sistent';
import LoadTestTimerDialog from '../load-test-timer-dialog';

export type TimedRun = { duration: string };

interface RunTimerModalProps {
  run?: TimedRun;
  onClose: () => void;
}

/**
 * RunTimerModal shows the countdown for a run whose wizard has already closed.
 * Closing it only hides the timer; the run keeps going.
 */
const RunTimerModal: React.FC<RunTimerModalProps> = ({ run, onClose }) => (
  <Modal open={!!run} title="Performance Test" closeModal={onClose} maxWidth="sm">
    <LoadTestTimerDialog
      open={!!run}
      t={run?.duration}
      onClose={onClose}
      countDownComplete={onClose}
    />
  </Modal>
);

export default RunTimerModal;

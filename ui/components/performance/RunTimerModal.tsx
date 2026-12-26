import React from 'react';
import { Modal } from '@sistent/sistent';
import LoadTestTimerDialog from '../load-test-timer-dialog';

export type TimedRun = { id: string; duration: string };

interface RunTimerModalProps {
  run?: TimedRun;
  onClose: () => void;
}

/**
 * RunTimerModal shows the countdown for a run whose wizard has already closed.
 * Closing it only hides the timer; the run keeps going. It stays open at zero,
 * because saving the profile and server teardown make a run outlast its duration.
 */
const RunTimerModal: React.FC<RunTimerModalProps> = ({ run, onClose }) => (
  <Modal open={!!run} title="Performance Test" closeModal={onClose} maxWidth="sm">
    <LoadTestTimerDialog key={run?.id} open={!!run} t={run?.duration} onClose={onClose} />
  </Modal>
);

export default RunTimerModal;

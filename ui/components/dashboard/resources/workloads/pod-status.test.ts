import { describe, expect, it } from 'vitest';
import { getPodSummary } from './pod-status';

const INITIALIZED = { type: 'Initialized', status: 'True' };
const READY = { type: 'Ready', status: 'True' };

const running = (name = 'app') => ({ name, ready: true, started: true, state: { running: {} } });
const waiting = (reason: string, name = 'app') => ({ name, state: { waiting: { reason } } });
const terminated = (details: object, name = 'app') => ({ name, state: { terminated: details } });

const summary = (status: object, spec: object = {}, deletionTimestamp?: string) =>
  getPodSummary(
    JSON.stringify({ containers: [{ name: 'app' }], ...spec }),
    JSON.stringify(status),
    deletionTimestamp,
  );

const twoContainers = { containers: [{ name: 'app' }, { name: 'worker' }] };

describe('getPodSummary', () => {
  it.each([
    ['running', { phase: 'Running', containerStatuses: [running()] }, '1/1', 'Running'],
    ['pending without container statuses', { phase: 'Pending' }, '0/1', 'Pending'],
    [
      'running but not ready',
      { phase: 'Running', containerStatuses: [{ ...running(), ready: false }] },
      '0/1',
      'Running',
    ],
    [
      'crash looping while the phase is Running',
      { phase: 'Running', containerStatuses: [waiting('CrashLoopBackOff')] },
      '0/1',
      'CrashLoopBackOff',
    ],
    [
      'failing to pull its image',
      { phase: 'Pending', containerStatuses: [waiting('ImagePullBackOff')] },
      '0/1',
      'ImagePullBackOff',
    ],
    [
      'completed',
      {
        phase: 'Succeeded',
        containerStatuses: [terminated({ exitCode: 0, reason: 'Completed' })],
      },
      '0/1',
      'Completed',
    ],
    [
      'terminated by a signal without a reason',
      { phase: 'Failed', containerStatuses: [terminated({ exitCode: 137, signal: 9 })] },
      '0/1',
      'Signal:9',
    ],
    [
      'terminated with an exit code without a reason',
      { phase: 'Failed', containerStatuses: [terminated({ exitCode: 2 })] },
      '0/1',
      'ExitCode:2',
    ],
    [
      'terminated without an exit code',
      { phase: 'Failed', containerStatuses: [terminated({})] },
      '0/1',
      'ExitCode:0',
    ],
    ['evicted', { phase: 'Failed', reason: 'Evicted' }, '0/1', 'Evicted'],
    [
      'held by a scheduling gate',
      {
        phase: 'Pending',
        conditions: [{ type: 'PodScheduled', status: 'False', reason: 'SchedulingGated' }],
      },
      '0/1',
      'SchedulingGated',
    ],
  ])('reports a Pod that is %s', (_, status, ready, expected) => {
    expect(summary(status)).toEqual({ ready, status: expected });
  });

  describe('with several containers', () => {
    const completed = terminated({ exitCode: 0, reason: 'Completed' });

    it('counts only the ready containers', () => {
      expect(
        summary(
          { phase: 'Running', containerStatuses: [running(), waiting('CrashLoopBackOff')] },
          twoContainers,
        ),
      ).toEqual({ ready: '1/2', status: 'CrashLoopBackOff' });
    });

    it.each([
      ['Running when the Pod is ready', [READY], [completed, running('worker')], '1/2', 'Running'],
      ['NotReady when it is not', [], [completed, running('worker')], '1/2', 'NotReady'],
      [
        'the error when another container failed',
        [],
        [completed, terminated({ exitCode: 1, reason: 'Error' }, 'worker')],
        '0/2',
        'Error',
      ],
    ])('reports a completed container as %s', (_, conditions, containerStatuses, ready, status) => {
      expect(summary({ phase: 'Running', conditions, containerStatuses }, twoContainers)).toEqual({
        ready,
        status,
      });
    });
  });

  describe('with init containers', () => {
    const spec = { initContainers: [{ name: 'setup' }, { name: 'migrate' }] };
    const done = terminated({ exitCode: 0, reason: 'Completed' }, 'setup');
    const blockedApp = waiting('PodInitializing');

    it.each([
      ['progress', { name: 'migrate', state: { running: {} } }, 'Init:1/2'],
      ['progress before it starts', waiting('PodInitializing', 'migrate'), 'Init:1/2'],
      ['a waiting reason', waiting('CrashLoopBackOff', 'migrate'), 'Init:CrashLoopBackOff'],
      ['a failure', terminated({ exitCode: 1, reason: 'Error' }, 'migrate'), 'Init:Error'],
      ['an exit code', terminated({ exitCode: 3 }, 'migrate'), 'Init:ExitCode:3'],
      ['a signal', terminated({ exitCode: 137, signal: 9 }, 'migrate'), 'Init:Signal:9'],
    ])('shows %s of the one blocking startup', (_, migrate, status) => {
      expect(
        summary(
          {
            phase: 'Pending',
            initContainerStatuses: [done, migrate],
            containerStatuses: [blockedApp],
          },
          spec,
        ),
      ).toEqual({ ready: '0/1', status });
    });

    it('ignores them once they have completed', () => {
      expect(
        summary(
          {
            phase: 'Running',
            conditions: [INITIALIZED],
            initContainerStatuses: [done, { ...done, name: 'migrate' }],
            containerStatuses: [running()],
          },
          spec,
        ),
      ).toEqual({ ready: '1/1', status: 'Running' });
    });
  });

  describe('with a sidecar', () => {
    const spec = { initContainers: [{ name: 'logs', restartPolicy: 'Always' }] };

    it.each([
      ['ready', running('logs'), '2/2'],
      ['not ready', { ...running('logs'), ready: false }, '1/2'],
    ])('counts it towards readiness when it is %s', (_, logs, ready) => {
      expect(
        summary(
          { phase: 'Running', initContainerStatuses: [logs], containerStatuses: [running()] },
          spec,
        ),
      ).toEqual({ ready, status: 'Running' });
    });

    it('keeps reporting a sidecar that crashes after initialization, as kubectl does', () => {
      expect(
        summary(
          {
            phase: 'Running',
            conditions: [INITIALIZED],
            initContainerStatuses: [
              { ...waiting('CrashLoopBackOff', 'logs'), ready: false, started: false },
            ],
            containerStatuses: [running()],
          },
          spec,
        ),
      ).toEqual({ ready: '1/2', status: 'Init:CrashLoopBackOff' });
    });
  });

  describe('when the Pod is being deleted', () => {
    const deletedAt = '2027-01-02T00:00:00Z';

    it.each([
      ['Terminating', { phase: 'Running', containerStatuses: [running()] }],
      ['Unknown', { phase: 'Running', reason: 'NodeLost' }],
      ['Evicted', { phase: 'Failed', reason: 'Evicted' }],
      [
        'Completed',
        {
          phase: 'Succeeded',
          containerStatuses: [terminated({ exitCode: 0, reason: 'Completed' })],
        },
      ],
    ])('shows %s', (expected, status) => {
      expect(summary(status, {}, deletedAt).status).toBe(expected);
    });
  });

  it.each([undefined, null, '', '{', '123', '[]'])(
    'is blank when the spec or status is %j',
    (unreadable) => {
      const blank = { ready: '', status: '' };
      expect(getPodSummary('{"containers":[]}', unreadable)).toEqual(blank);
      expect(getPodSummary(unreadable, '{"phase":"Running"}')).toEqual(blank);
    },
  );

  it('ignores null lists and entries', () => {
    expect(
      summary({
        phase: 'Running',
        conditions: null,
        initContainerStatuses: null,
        containerStatuses: [null, running()],
      }),
    ).toEqual({ ready: '1/1', status: 'Running' });
  });
});

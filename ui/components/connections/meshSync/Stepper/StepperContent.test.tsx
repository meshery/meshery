import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { EVENT_TYPES } from 'lib/event-types';
import { CredentialDetails, SelectConnection } from './StepperContent';

const notify = vi.fn();
const processConnectionRegistration = vi.fn();

vi.mock('@sistent/sistent', () => {
  const Passthrough = ({ children }) => <div>{children}</div>;
  return {
    Box: Passthrough,
    Checkbox: (props) => <input type="checkbox" {...props} />,
    FormControl: Passthrough,
    InputLabel: Passthrough,
    ListItemText: ({ primary }) => <span>{primary}</span>,
    MenuItem: Passthrough,
    OutlinedInput: () => null,
    Select: Passthrough,
    Typography: Passthrough,
  };
});

vi.mock('./StepperContentWrapper', () => ({
  default: ({ children, btnText, handleCallback, disabled }) => (
    <div>
      {children}
      <button type="button" disabled={disabled} onClick={handleCallback}>
        {btnText ?? 'Next'}
      </button>
    </div>
  ),
}));

vi.mock('./Notification', () => ({
  default: ({ title, message, retry, onRetry }) => (
    <div data-testid="inline-notification">
      <span>{title ?? 'default-title'}</span>
      <span>{message}</span>
      {retry && (
        <button type="button" onClick={onRetry}>
          Retry
        </button>
      )}
    </div>
  ),
}));

vi.mock('../../../meshery-mesh-interface/PatternService/RJSF_wrapper', () => ({
  default: ({ onChange, disabled }) => (
    <>
      <span>{disabled ? 'form-disabled' : 'form-enabled'}</span>
      <button
        type="button"
        onClick={() => onChange({ selectedConnectionType: 'Prometheus Connection' })}
      >
        pick-prometheus
      </button>
      <button type="button" onClick={() => onChange({ secret: 'token' })}>
        fill-credential
      </button>
    </>
  ),
}));

vi.mock('@/components/shared/FormFields/rjsf-utils/common', () => ({
  selectCompSchema: () => ({}),
}));

vi.mock('../../../../utils/utils', () => ({
  JsonParse: (value) => (value ? JSON.parse(value) : {}),
  randomPatternNameGenerator: () => 'name',
}));

vi.mock('@/rtk-query/connection', () => ({
  useProcessConnectionRegistrationMutation: () => [processConnectionRegistration],
}));

vi.mock('@/utils/hooks/useAllUserCredentials', () => ({
  useAllUserCredentials: () => ({ credentials: [] }),
}));

vi.mock('@/utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

const rejectWith = (error: unknown) => ({ unwrap: () => Promise.reject(error) });
const resolveWith = (value: unknown = {}) => ({ unwrap: () => Promise.resolve(value) });

const sharedData = {
  kind: 'prometheus',
  connection: { id: 'conn-1', type: 'Platform', subType: 'Observability' },
  componentForm: { name: 'prom' },
  schemas: { connection: {}, credential: {} },
  onClose: vi.fn(),
};

const statusesSent = () =>
  processConnectionRegistration.mock.calls.map(([arg]) => arg?.body?.status);

describe('MeshSync stepper error feedback', () => {
  beforeEach(() => {
    notify.mockReset();
    processConnectionRegistration.mockReset();
  });

  it('notifies the user when starting the registration fails, and stays on the step', async () => {
    processConnectionRegistration.mockReturnValue(rejectWith({ data: 'boom' }));
    const handleNext = vi.fn();
    render(<SelectConnection setSharedData={vi.fn()} handleNext={handleNext} />);

    fireEvent.click(screen.getByText('pick-prometheus'));

    await waitFor(() => expect(notify).toHaveBeenCalledTimes(1));
    expect(notify.mock.calls[0][0]).toMatchObject({ event_type: EVENT_TYPES.ERROR });
    expect(notify.mock.calls[0][0].message).toContain('boom');
    expect(handleNext).not.toHaveBeenCalled();
    expect(screen.getByText('Registration Failed')).toBeDefined();
  });

  it('retries starting the registration for the same kind', async () => {
    processConnectionRegistration
      .mockReturnValueOnce(rejectWith({}))
      .mockReturnValueOnce(resolveWith({ connection: {}, credential: {} }));
    const handleNext = vi.fn();
    render(<SelectConnection setSharedData={vi.fn()} handleNext={handleNext} />);

    fireEvent.click(screen.getByText('pick-prometheus'));
    fireEvent.click(await screen.findByText('Retry'));

    await waitFor(() => expect(handleNext).toHaveBeenCalledTimes(1));
    expect(processConnectionRegistration.mock.calls.map(([arg]) => arg.body)).toEqual([
      { kind: 'Prometheus', status: 'initialize' },
      { kind: 'Prometheus', status: 'initialize' },
    ]);
    expect(screen.queryByText('Registration Failed')).toBeNull();
  });

  it('disables the kind picker while registration is starting and clears a stale error on retry', async () => {
    let finishInit: (value: unknown) => void = () => {};
    processConnectionRegistration.mockReturnValueOnce(rejectWith({})).mockReturnValueOnce({
      unwrap: () =>
        new Promise((resolve) => {
          finishInit = resolve;
        }),
    });
    const handleNext = vi.fn();
    render(<SelectConnection setSharedData={vi.fn()} handleNext={handleNext} />);

    fireEvent.click(screen.getByText('pick-prometheus'));
    fireEvent.click(await screen.findByText('Retry'));

    expect(await screen.findByText('form-disabled')).toBeDefined();
    expect(screen.queryByText('Registration Failed')).toBeNull();
    fireEvent.click(screen.getByText('pick-prometheus'));
    expect(processConnectionRegistration).toHaveBeenCalledTimes(2);

    finishInit({ connection: {}, credential: {} });
    await waitFor(() => expect(handleNext).toHaveBeenCalledTimes(1));
    expect(screen.getByText('form-enabled')).toBeDefined();
  });

  it('notifies and offers a verification retry when verification fails', async () => {
    processConnectionRegistration.mockReturnValue(rejectWith({}));
    render(
      <CredentialDetails
        sharedData={sharedData}
        handleNext={vi.fn()}
        handleRegistrationComplete={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByText('fill-credential'));
    fireEvent.click(screen.getByText('Verify Connection'));

    await screen.findByText('Credential for prometheus verification failed');
    expect(notify).toHaveBeenCalledTimes(1);
    expect(notify.mock.calls[0][0].message).toContain('Unable to verify prometheus connection');
    expect(notify.mock.calls[0][0].event_type).toEqual(EVENT_TYPES.ERROR);

    fireEvent.click(screen.getByText('Retry'));
    await waitFor(() => expect(statusesSent()).toEqual(['register', 'register']));
  });

  it('reports a failed connect as a connection failure and retries only the connect step', async () => {
    processConnectionRegistration
      .mockReturnValueOnce(resolveWith())
      .mockReturnValueOnce(rejectWith({}))
      .mockReturnValueOnce(resolveWith());
    render(
      <CredentialDetails
        sharedData={sharedData}
        handleNext={vi.fn()}
        handleRegistrationComplete={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByText('fill-credential'));
    fireEvent.click(screen.getByText('Verify Connection'));

    await screen.findByText('Connecting to prometheus failed');
    expect(screen.getByText('Connection Failed')).toBeDefined();
    expect(notify).toHaveBeenCalledTimes(1);
    expect(notify.mock.calls[0][0].message).toContain('Unable to connect to prometheus');
    expect(notify.mock.calls[0][0].event_type).toEqual(EVENT_TYPES.ERROR);
    // The credential was verified for this registration; it must not change
    // before the connect retry, and the button says what it will do.
    expect(screen.getByText('Retry Connect')).toBeDefined();
    expect((document.getElementById('bypass_verification') as HTMLInputElement).disabled).toBe(
      true,
    );

    fireEvent.click(screen.getByText('Retry'));
    await screen.findByText('Credential for prometheus created');
    expect(statusesSent()).toEqual(['register', 'connect', 'connect']);
  });

  describe('when the wizard is closed while a request is in flight', () => {
    const deferred = () => {
      let resolve: (value: unknown) => void = () => {};
      let reject: (error: unknown) => void = () => {};
      const promise = new Promise((res, rej) => {
        resolve = res;
        reject = rej;
      });
      return { request: { unwrap: () => promise }, resolve, reject };
    };

    it('does not report a failed registration start', async () => {
      const init = deferred();
      processConnectionRegistration.mockReturnValueOnce(init.request);
      const { unmount } = render(<SelectConnection setSharedData={vi.fn()} handleNext={vi.fn()} />);

      fireEvent.click(screen.getByText('pick-prometheus'));
      unmount();
      init.reject({});
      await new Promise((r) => setTimeout(r, 0));

      expect(notify).not.toHaveBeenCalled();
    });

    it('does not report a failed verify', async () => {
      const register = deferred();
      processConnectionRegistration.mockReturnValueOnce(register.request);
      const { unmount } = render(
        <CredentialDetails
          sharedData={sharedData}
          handleNext={vi.fn()}
          handleRegistrationComplete={vi.fn()}
        />,
      );

      fireEvent.click(screen.getByText('fill-credential'));
      fireEvent.click(screen.getByText('Verify Connection'));
      unmount();
      register.reject({});
      await new Promise((r) => setTimeout(r, 0));

      expect(notify).not.toHaveBeenCalled();
    });

    it('does not send connect for the cancelled registration', async () => {
      const register = deferred();
      processConnectionRegistration.mockReturnValueOnce(register.request);
      const { unmount } = render(
        <CredentialDetails
          sharedData={sharedData}
          handleNext={vi.fn()}
          handleRegistrationComplete={vi.fn()}
        />,
      );

      fireEvent.click(screen.getByText('fill-credential'));
      fireEvent.click(screen.getByText('Verify Connection'));
      unmount();
      register.resolve({});
      await new Promise((r) => setTimeout(r, 0));

      expect(statusesSent()).toEqual(['register']);
      expect(notify).not.toHaveBeenCalled();
    });
  });

  it('hides the previous failure while a retry is in flight', async () => {
    let finishRetry: (value: unknown) => void = () => {};
    processConnectionRegistration
      .mockReturnValueOnce(resolveWith())
      .mockReturnValueOnce(rejectWith({}))
      .mockReturnValueOnce({
        unwrap: () =>
          new Promise((resolve) => {
            finishRetry = resolve;
          }),
      });
    render(
      <CredentialDetails
        sharedData={sharedData}
        handleNext={vi.fn()}
        handleRegistrationComplete={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByText('fill-credential'));
    fireEvent.click(screen.getByText('Verify Connection'));
    await screen.findByText('Connecting to prometheus failed');

    fireEvent.click(screen.getByText('Retry'));
    await waitFor(() => expect(screen.queryByText('Connecting to prometheus failed')).toBeNull());
    expect(screen.queryByText('Retry')).toBeNull();
    expect(screen.getByText('Retry Connect')).toBeDefined();

    finishRetry({});
    await screen.findByText('Credential for prometheus created');
  });

  it('shows success only after connect finishes and ignores clicks while it is in flight', async () => {
    let finishConnect: (value: unknown) => void = () => {};
    processConnectionRegistration.mockReturnValueOnce(resolveWith()).mockReturnValueOnce({
      unwrap: () =>
        new Promise((resolve) => {
          finishConnect = resolve;
        }),
    });
    const handleNext = vi.fn();
    render(
      <CredentialDetails
        sharedData={sharedData}
        handleNext={handleNext}
        handleRegistrationComplete={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByText('fill-credential'));
    const button = screen.getByText('Verify Connection');
    fireEvent.click(button);
    await waitFor(() => expect(statusesSent()).toEqual(['register', 'connect']));

    fireEvent.click(button);
    expect(statusesSent()).toEqual(['register', 'connect']);
    expect(screen.queryByText('Credential for prometheus created')).toBeNull();
    expect(screen.queryByText('Next')).toBeNull();

    finishConnect({});
    await screen.findByText('Credential for prometheus created');
    expect(screen.getByText('Next')).toBeDefined();
    expect(handleNext).not.toHaveBeenCalled();
  });
});

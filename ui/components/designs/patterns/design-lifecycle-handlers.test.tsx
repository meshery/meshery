import React from 'react';
import { render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

const parseDesignFileMock = vi.fn((fileContents: string) => ({ parsed: fileContents }));

vi.mock('@sistent/sistent', async (importOriginal) => {
  const actual = await importOriginal<Record<string, unknown>>();
  return {
    ...actual,
    ModalBody: ({ children }: any) => <div data-testid="modal-body">{children}</div>,
  };
});

vi.mock('@/assets/icons', () => ({
  DoneAll: () => <svg data-testid="done-all" />,
}));

vi.mock('../../../public/static/img/UndeployIcon', () => ({
  default: () => <svg data-testid="undeploy-icon" />,
}));

vi.mock('@/assets/icons/DryRunIcon', () => ({
  default: () => <svg data-testid="dry-run-icon" />,
}));

vi.mock('@/assets/icons/CheckIcon', () => ({
  default: () => <svg data-testid="check-icon" />,
}));

vi.mock('../lifecycle/DeployStepper', () => ({
  DeployStepper: ({ design, canNavigateToErrors }: any) => (
    <div
      data-testid="deploy-stepper"
      data-design={JSON.stringify(design)}
      data-navigable={String(canNavigateToErrors)}
    />
  ),
  UnDeployStepper: ({ design, canNavigateToErrors }: any) => (
    <div
      data-testid="undeploy-stepper"
      data-design={JSON.stringify(design)}
      data-navigable={String(canNavigateToErrors)}
    />
  ),
}));

vi.mock('../lifecycle/DryRun', () => ({
  DryRunDesign: ({ design, canNavigateToErrors }: any) => (
    <div
      data-testid="dry-run-design"
      data-design={JSON.stringify(design)}
      data-navigable={String(canNavigateToErrors)}
    />
  ),
}));

vi.mock('../lifecycle/ValidateDesign', () => ({
  ValidateDesign: ({ design, canNavigateToErrors }: any) => (
    <div
      data-testid="validate-design"
      data-design={JSON.stringify(design)}
      data-navigable={String(canNavigateToErrors)}
    />
  ),
}));

vi.mock('../lifecycle/common', () => ({
  DEPLOYMENT_TYPE: { DEPLOY: 'deploy', UNDEPLOY: 'undeploy' },
}));

vi.mock('../../../utils/utils', () => ({
  parseDesignFile: (file: string) => parseDesignFileMock(file),
}));

import { buildDesignLifecycleHandlers } from './design-lifecycle-handlers';

const makeDeps = () => {
  const designLifecycleModal = {
    openModal: vi.fn(),
    closeModal: vi.fn(),
  };
  return {
    designLifecycleModal,
    designValidationActorRef: { send: vi.fn() },
    selectedK8sContexts: ['ctx-a'],
    handleDeploy: vi.fn(),
    handleUndeploy: vi.fn(),
    notify: vi.fn(),
  };
};

describe('buildDesignLifecycleHandlers', () => {
  it('returns all modal and direct lifecycle handlers', () => {
    const handlers = buildDesignLifecycleHandlers(makeDeps());
    expect(typeof handlers.openDeployModal).toBe('function');
    expect(typeof handlers.openUndeployModal).toBe('function');
    expect(typeof handlers.openDryRunModal).toBe('function');
    expect(typeof handlers.openValidateModal).toBe('function');
    expect(typeof handlers.directDeploy).toBe('function');
    expect(typeof handlers.directUndeploy).toBe('function');
    expect(typeof handlers.directDryRun).toBe('function');
    expect(typeof handlers.directValidate).toBe('function');
  });

  it('openDeployModal stops propagation and opens a modal containing the DeployStepper', () => {
    const deps = makeDeps();
    const handlers = buildDesignLifecycleHandlers(deps);
    const stop = vi.fn();
    handlers.openDeployModal({ stopPropagation: stop } as any, 'yaml-bytes', 'My Design');

    expect(stop).toHaveBeenCalled();
    expect(deps.designLifecycleModal.openModal).toHaveBeenCalled();
    const args = deps.designLifecycleModal.openModal.mock.calls[0][0];
    expect(args.title).toBe('Deploy design "My Design"');
    expect(parseDesignFileMock).toHaveBeenCalledWith('yaml-bytes');

    render(args.reactNode);
    expect(screen.getByTestId('deploy-stepper')).toBeInTheDocument();
    // The designs page has no designer to deep-link errors into.
    expect(screen.getByTestId('deploy-stepper')).toHaveAttribute('data-navigable', 'false');
  });

  it('openUndeployModal opens a modal with an UnDeployStepper', () => {
    const deps = makeDeps();
    const handlers = buildDesignLifecycleHandlers(deps);
    handlers.openUndeployModal({ stopPropagation: vi.fn() } as any, 'yaml', 'X');

    const args = deps.designLifecycleModal.openModal.mock.calls[0][0];
    expect(args.title).toBe('Undeploy design "X"');
    render(args.reactNode);
    expect(screen.getByTestId('undeploy-stepper')).toBeInTheDocument();
    // The designs page has no designer to deep-link errors into.
    expect(screen.getByTestId('undeploy-stepper')).toHaveAttribute('data-navigable', 'false');
  });

  it('openDryRunModal opens a modal with a DryRunDesign body', () => {
    const deps = makeDeps();
    const handlers = buildDesignLifecycleHandlers(deps);
    handlers.openDryRunModal({ stopPropagation: vi.fn() } as any, 'yaml', 'X');

    const args = deps.designLifecycleModal.openModal.mock.calls[0][0];
    expect(args.title).toBe('Dryrun design "X"');
    render(args.reactNode);
    expect(screen.getByTestId('dry-run-design')).toBeInTheDocument();
    // The designs page has no designer to deep-link errors into.
    expect(screen.getByTestId('dry-run-design')).toHaveAttribute('data-navigable', 'false');
  });

  it('openValidateModal opens a modal with a ValidateDesign body', () => {
    const deps = makeDeps();
    const handlers = buildDesignLifecycleHandlers(deps);
    handlers.openValidateModal({ stopPropagation: vi.fn() } as any, 'yaml', 'X');

    const args = deps.designLifecycleModal.openModal.mock.calls[0][0];
    expect(args.title).toBe('Validate design "X"');
    render(args.reactNode);
    expect(screen.getByTestId('validate-design')).toBeInTheDocument();
    // The designs page has no designer to deep-link errors into.
    expect(screen.getByTestId('validate-design')).toHaveAttribute('data-navigable', 'false');
  });

  it('directDeploy executes handleDeploy and notifies the user', async () => {
    const deps = makeDeps();
    const handlers = buildDesignLifecycleHandlers(deps);
    const stop = vi.fn();

    await handlers.directDeploy(
      { stopPropagation: stop } as any,
      'yaml-bytes',
      'My Design',
      'id-123',
    );

    expect(stop).toHaveBeenCalled();
    expect(deps.handleDeploy).toHaveBeenCalledWith({
      design: expect.objectContaining({ id: 'id-123', parsed: 'yaml-bytes' }),
      selectedK8sContexts: ['ctx-a'],
    });
    expect(deps.notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Deploying design "My Design"',
      }),
    );
  });

  it('directUndeploy executes handleUndeploy and notifies the user', async () => {
    const deps = makeDeps();
    const handlers = buildDesignLifecycleHandlers(deps);
    const stop = vi.fn();

    await handlers.directUndeploy(
      { stopPropagation: stop } as any,
      'yaml-bytes',
      'My Design',
      'id-123',
    );

    expect(stop).toHaveBeenCalled();
    expect(deps.handleUndeploy).toHaveBeenCalledWith({
      design: expect.objectContaining({ id: 'id-123', parsed: 'yaml-bytes' }),
      selectedK8sContexts: ['ctx-a'],
    });
    expect(deps.notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Undeploying design "My Design"',
      }),
    );
  });

  it('directDryRun dispatches dry run command to validation actor and notifies', () => {
    const deps = makeDeps();
    const handlers = buildDesignLifecycleHandlers(deps);
    const stop = vi.fn();

    handlers.directDryRun({ stopPropagation: stop } as any, 'yaml-bytes', 'My Design');

    expect(stop).toHaveBeenCalled();
    expect(deps.designValidationActorRef.send).toHaveBeenCalled();
    expect(deps.notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Running dry run for design "My Design"',
      }),
    );
  });

  it('directValidate dispatches validation schema command to validation actor and notifies', () => {
    const deps = makeDeps();
    const handlers = buildDesignLifecycleHandlers(deps);
    const stop = vi.fn();

    handlers.directValidate({ stopPropagation: stop } as any, 'yaml-bytes', 'My Design');

    expect(stop).toHaveBeenCalled();
    expect(deps.designValidationActorRef.send).toHaveBeenCalled();
    expect(deps.notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Validating design "My Design"',
      }),
    );
  });

  it('direct handlers emit error notifications and abort when design parsing fails', async () => {
    parseDesignFileMock.mockReturnValueOnce(null as any);
    const deps = makeDeps();
    const handlers = buildDesignLifecycleHandlers(deps);
    const expectedError = expect.objectContaining({
      message: 'Failed to parse design "Bad Design"',
      event_type: expect.objectContaining({ type: 'error' }),
    });

    await handlers.directDeploy(undefined, 'invalid-yaml', 'Bad Design', 'id-1');
    expect(deps.handleDeploy).not.toHaveBeenCalled();
    expect(deps.notify).toHaveBeenCalledTimes(1);
    expect(deps.notify).toHaveBeenCalledWith(expectedError);

    deps.notify.mockClear();
    parseDesignFileMock.mockReturnValueOnce(null as any);
    await handlers.directUndeploy(undefined, 'invalid-yaml', 'Bad Design', 'id-1');
    expect(deps.handleUndeploy).not.toHaveBeenCalled();
    expect(deps.notify).toHaveBeenCalledTimes(1);
    expect(deps.notify).toHaveBeenCalledWith(expectedError);

    deps.notify.mockClear();
    parseDesignFileMock.mockReturnValueOnce(null as any);
    handlers.directDryRun(undefined, 'invalid-yaml', 'Bad Design');
    expect(deps.designValidationActorRef.send).not.toHaveBeenCalled();
    expect(deps.notify).toHaveBeenCalledTimes(1);
    expect(deps.notify).toHaveBeenCalledWith(expectedError);

    deps.notify.mockClear();
    parseDesignFileMock.mockReturnValueOnce(null as any);
    handlers.directValidate(undefined, 'invalid-yaml', 'Bad Design');
    expect(deps.designValidationActorRef.send).not.toHaveBeenCalled();
    expect(deps.notify).toHaveBeenCalledTimes(1);
    expect(deps.notify).toHaveBeenCalledWith(expectedError);
  });

  it('directDeploy and directUndeploy emit error and abort when selectedK8sContexts is empty', async () => {
    const deps = { ...makeDeps(), selectedK8sContexts: [] };
    const handlers = buildDesignLifecycleHandlers(deps);

    await handlers.directDeploy(undefined, 'yaml', 'My Design', 'id-1');
    expect(deps.handleDeploy).not.toHaveBeenCalled();
    expect(deps.notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: expect.stringContaining('No Kubernetes context selected'),
        event_type: expect.objectContaining({ type: 'error' }),
      }),
    );

    deps.notify.mockClear();
    await handlers.directUndeploy(undefined, 'yaml', 'My Design', 'id-1');
    expect(deps.handleUndeploy).not.toHaveBeenCalled();
    expect(deps.notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: expect.stringContaining('No Kubernetes context selected'),
        event_type: expect.objectContaining({ type: 'error' }),
      }),
    );
  });

  it('directDeploy and directUndeploy prompt with modalRef and abort if cancelled', async () => {
    const modalRef = { current: { show: vi.fn().mockResolvedValue('CANCEL') } };
    const deps = { ...makeDeps(), modalRef };
    const handlers = buildDesignLifecycleHandlers(deps);

    await handlers.directDeploy(undefined, 'yaml', 'My Design', 'id-1');
    expect(modalRef.current.show).toHaveBeenCalledWith(
      expect.objectContaining({ primaryOption: 'DEPLOY' }),
    );
    expect(deps.handleDeploy).not.toHaveBeenCalled();

    modalRef.current.show.mockResolvedValueOnce('DEPLOY');
    await handlers.directDeploy(undefined, 'yaml', 'My Design', 'id-1');
    expect(deps.handleDeploy).toHaveBeenCalledTimes(1);

    modalRef.current.show.mockResolvedValueOnce('CANCEL');
    await handlers.directUndeploy(undefined, 'yaml', 'My Design', 'id-1');
    expect(deps.handleUndeploy).not.toHaveBeenCalled();

    modalRef.current.show.mockResolvedValueOnce('UNDEPLOY');
    await handlers.directUndeploy(undefined, 'yaml', 'My Design', 'id-1');
    expect(deps.handleUndeploy).toHaveBeenCalledTimes(1);
  });

  it('directDeploy notifies INFO before await and reports ERROR on { error } or rejection', async () => {
    const deps = makeDeps();
    let resolveDeploy: (v: unknown) => void = () => {};
    deps.handleDeploy.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveDeploy = resolve;
        }),
    );
    const handlers = buildDesignLifecycleHandlers(deps);

    const deployPromise = handlers.directDeploy(undefined, 'yaml', 'My Design', 'id-1');
    expect(deps.notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Deploying design "My Design"',
        event_type: expect.objectContaining({ type: 'info' }),
      }),
    );

    resolveDeploy({ error: { data: { message: 'cluster unreachable' } } });
    await deployPromise;

    expect(deps.notify).toHaveBeenLastCalledWith(
      expect.objectContaining({
        message: 'Failed to deploy design "My Design": cluster unreachable',
        event_type: expect.objectContaining({ type: 'error' }),
      }),
    );

    deps.notify.mockClear();
    deps.handleUndeploy.mockRejectedValueOnce(new Error('network error'));
    await handlers.directUndeploy(undefined, 'yaml', 'My Design', 'id-1');
    expect(deps.notify).toHaveBeenLastCalledWith(
      expect.objectContaining({
        message: 'Failed to undeploy design "My Design": network error',
        event_type: expect.objectContaining({ type: 'error' }),
      }),
    );
  });

  it('directValidate and directDryRun guard missing actor and notify on completion results', () => {
    const depsNoActor = { ...makeDeps(), designValidationActorRef: undefined };
    const noActorHandlers = buildDesignLifecycleHandlers(depsNoActor);

    noActorHandlers.directValidate(undefined, 'yaml', 'My Design');
    expect(depsNoActor.notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: expect.stringContaining('unavailable'),
        event_type: expect.objectContaining({ type: 'error' }),
      }),
    );

    const deps = makeDeps();
    const handlers = buildDesignLifecycleHandlers(deps);

    handlers.directValidate(undefined, 'yaml', 'My Design');
    const validateCmd = deps.designValidationActorRef.send.mock.calls[0][0];
    validateCmd.returnAddress.send({
      type: 'DESIGN_VALIDATION_DONE',
      data: { validationResults: { comp1: { errors: [] } } },
    });
    expect(deps.notify).toHaveBeenLastCalledWith(
      expect.objectContaining({
        message: 'Validation passed for "My Design"',
        event_type: expect.objectContaining({ type: 'success' }),
      }),
    );

    handlers.directDryRun(undefined, 'yaml', 'My Design');
    const dryRunCmd = deps.designValidationActorRef.send.mock.calls[1][0];
    dryRunCmd.returnAddress.send({
      type: 'DESIGN_VALIDATION_DONE',
      data: { validationResults: [{ type: 'ComponentError', errors: ['err1', 'err2'] }] },
    });
    expect(deps.notify).toHaveBeenLastCalledWith(
      expect.objectContaining({
        message: 'Dry run found 2 errors in "My Design"',
        event_type: expect.objectContaining({ type: 'error' }),
      }),
    );
  });
});

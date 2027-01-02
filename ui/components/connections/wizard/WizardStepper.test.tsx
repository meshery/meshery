import React from 'react';
import { render } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const setActiveStepMock = vi.fn();

vi.mock('@sistent/sistent', () => ({
  CustomizedStepper: ({ children }: any) => <div data-testid="stepper">{children}</div>,
  useStepper: () => ({
    activeStep: 0,
    setActiveStep: setActiveStepMock,
  }),
}));

import WizardStepper, { WizardStepperStep } from './WizardStepper';

const makeSteps = (count: number): WizardStepperStep[] =>
  Array.from({ length: count }, (_, idx) => ({
    label: `Step ${idx + 1}`,
    icon: <span>{idx + 1}</span>,
    component: <div>Body {idx + 1}</div>,
  }));

describe('WizardStepper', () => {
  beforeEach(() => {
    setActiveStepMock.mockReset();
  });

  it('syncs activeIndex via setActiveStep on mount and when activeIndex changes', () => {
    const steps = makeSteps(3);
    const { rerender } = render(<WizardStepper steps={steps} activeIndex={0} />);
    expect(setActiveStepMock).toHaveBeenCalledWith(0);

    rerender(<WizardStepper steps={steps} activeIndex={2} />);
    expect(setActiveStepMock).toHaveBeenLastCalledWith(2);
    expect(setActiveStepMock).toHaveBeenCalledTimes(2);
  });

  it('remounts and re-applies activeIndex when steps.length changes', () => {
    const { rerender } = render(<WizardStepper steps={makeSteps(3)} activeIndex={1} />);
    expect(setActiveStepMock).toHaveBeenCalledTimes(1);
    expect(setActiveStepMock).toHaveBeenLastCalledWith(1);

    rerender(<WizardStepper steps={makeSteps(2)} activeIndex={1} />);
    expect(setActiveStepMock).toHaveBeenCalledTimes(2);
    expect(setActiveStepMock).toHaveBeenLastCalledWith(1);
  });
});

import React from 'react';
import { render, screen } from '@testing-library/react';
import '@testing-library/jest-dom';
import { describe, expect, it } from 'vitest';
import { TooltipIconButton } from './TooltipButton';

describe('TooltipIconButton', () => {
  it('uses the tooltip title as the accessible name by default', () => {
    render(
      <TooltipIconButton title="Close panel">
        <span aria-hidden="true">x</span>
      </TooltipIconButton>,
    );

    expect(screen.getByRole('button', { name: 'Close panel' })).toBeInTheDocument();
  });

  it('allows a caller-supplied aria-label to override the title', () => {
    render(
      <TooltipIconButton title="Close" aria-label="Close panel">
        <span aria-hidden="true">x</span>
      </TooltipIconButton>,
    );

    expect(screen.getByRole('button', { name: 'Close panel' })).toBeInTheDocument();
  });
});

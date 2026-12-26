import React from 'react';
import { render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

// Unlike Accordion.test.tsx this file does not mock @sistent/sistent, so the
// accessible name comes from the real IconButton rendering the real DOM button.
vi.mock('../../../../css/icons.styles', () => ({ iconSmall: {} }));
vi.mock('../helper', () => ({
  safeStringTitle: (v: any) => (v == null ? '' : String(v)),
}));

import SimpleAccordion from './Accordion';

describe('SimpleAccordion remove button with the real IconButton', () => {
  it('is announced as "Remove item"', () => {
    Element.prototype.scrollIntoView = vi.fn();
    render(
      <SimpleAccordion heading="thing" childProps={{ hasRemove: true, onRemoveItem: vi.fn() }}>
        <div>child</div>
      </SimpleAccordion>,
    );
    expect(screen.getByRole('button', { name: 'Remove item' })).toBeInTheDocument();
  });
});

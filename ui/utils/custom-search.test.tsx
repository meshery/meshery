import React, { useState } from 'react';
import { act, fireEvent, render, screen } from '@testing-library/react';
import '@testing-library/jest-dom';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import SearchBar from './custom-search';
import { SistentThemeProvider } from '@sistent/sistent';

const renderWithTheme = (ui) =>
  render(<SistentThemeProvider initialTheme="dark">{ui}</SistentThemeProvider>);

const StatefulSearchBar = () => {
  const [expanded, setExpanded] = useState(false);
  return <SearchBar expanded={expanded} setExpanded={setExpanded} placeholder="Search models" />;
};

describe('SearchBar', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('gives the search button an accessible name when collapsed', () => {
    renderWithTheme(
      <SearchBar expanded={false} setExpanded={() => {}} placeholder="Search models" />,
    );
    expect(screen.getByRole('button', { name: 'Search' })).toBeInTheDocument();
  });

  it('keeps the collapsed input out of the tab order and accessibility tree', () => {
    const { container } = renderWithTheme(
      <SearchBar expanded={false} setExpanded={() => {}} placeholder="Search models" />,
    );
    expect(screen.queryByRole('textbox', { name: 'Search models' })).not.toBeInTheDocument();
    const input = container.querySelector('input');
    expect(input).toBeDisabled();
    expect(input).toHaveAttribute('tabindex', '-1');
  });

  it('labels and enables the input when expanded', () => {
    renderWithTheme(<SearchBar expanded setExpanded={() => {}} placeholder="Search models" />);
    const input = screen.getByRole('textbox', { name: 'Search models' });
    expect(input).toBeEnabled();
    expect(input).toHaveAttribute('tabindex', '0');
  });

  it('expands and focuses the input when the Search button is clicked', () => {
    vi.useFakeTimers();
    renderWithTheme(<StatefulSearchBar />);

    fireEvent.click(screen.getByRole('button', { name: 'Search' }));
    act(() => {
      vi.advanceTimersByTime(300);
    });

    expect(screen.getByRole('textbox', { name: 'Search models' })).toHaveFocus();
  });

  it('skips the collapsed input when tabbing through the page', async () => {
    const user = userEvent.setup();
    const { container } = renderWithTheme(
      <>
        <button type="button">Before</button>
        <StatefulSearchBar />
        <button type="button">After</button>
      </>,
    );
    const input = container.querySelector('input');

    await user.tab();
    expect(screen.getByRole('button', { name: 'Before' })).toHaveFocus();
    expect(input).not.toHaveFocus();

    await user.tab();
    expect(screen.getByRole('button', { name: 'Search' })).toHaveFocus();
    expect(input).not.toHaveFocus();

    await user.tab();
    expect(screen.getByRole('button', { name: 'After' })).toHaveFocus();
    expect(input).not.toHaveFocus();
  });
});

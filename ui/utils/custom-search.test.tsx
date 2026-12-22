import React from 'react';
import { render, screen } from '@testing-library/react';
import '@testing-library/jest-dom';
import { describe, expect, it } from 'vitest';
import SearchBar from './custom-search';
import { SistentThemeProvider } from '@sistent/sistent';

const renderWithTheme = (ui) =>
  render(<SistentThemeProvider initialTheme="dark">{ui}</SistentThemeProvider>);

describe('SearchBar', () => {
  it('gives the search button an accessible name when collapsed', () => {
    renderWithTheme(
      <SearchBar expanded={false} setExpanded={() => {}} placeholder="Search models" />,
    );
    expect(screen.getByRole('button', { name: 'Search' })).toBeInTheDocument();
  });

  it('keeps the collapsed input out of the tab order', () => {
    renderWithTheme(
      <SearchBar expanded={false} setExpanded={() => {}} placeholder="Search models" />,
    );
    const input = screen.getByLabelText('Search models');
    expect(input).toBeDisabled();
    expect(input).toHaveAttribute('tabindex', '-1');
  });

  it('labels and enables the input when expanded', () => {
    renderWithTheme(<SearchBar expanded setExpanded={() => {}} placeholder="Search models" />);
    const input = screen.getByLabelText('Search models');
    expect(input).toBeEnabled();
    expect(input).toHaveAttribute('tabindex', '0');
  });
});

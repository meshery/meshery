import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ResponsiveImage } from './ResponsiveImage';

describe('ResponsiveImage', () => {
  it('preserves image attributes and responsive dimensions without adding a fallback', () => {
    render(
      <ResponsiveImage src="/static/img/example.svg" alt="Example icon" testId="example-icon" />,
    );

    const image = screen.getByTestId('example-icon');
    expect(image).toHaveAttribute('src', '/static/img/example.svg');
    expect(image).toHaveAttribute('alt', 'Example icon');
    expect(image).toHaveStyle({
      height: 'auto',
      width: 'auto',
      maxWidth: '140px',
      maxHeight: '85px',
      flexShrink: '0',
    });

    fireEvent.error(image);
    expect(image).toHaveAttribute('src', '/static/img/example.svg');
  });

  it('uses the optional fallback, prevents fallback error loops, and retries a changed source', () => {
    const { rerender } = render(
      <ResponsiveImage
        src="/static/img/broken.svg"
        alt="Example icon"
        testId="example-icon"
        fallbackSrc="/static/img/default.svg"
      />,
    );
    const image = screen.getByTestId('example-icon');

    fireEvent.error(image);
    expect(image).toHaveAttribute('src', '/static/img/default.svg');
    fireEvent.error(image);
    expect(image).toHaveAttribute('src', '/static/img/default.svg');

    rerender(
      <ResponsiveImage
        src="/static/img/updated.svg"
        alt="Example icon"
        testId="example-icon"
        fallbackSrc="/static/img/default.svg"
      />,
    );
    expect(image).toHaveAttribute('src', '/static/img/updated.svg');

    fireEvent.error(image);
    expect(image).toHaveAttribute('src', '/static/img/default.svg');
  });
});

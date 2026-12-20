import React from 'react';
import { render, screen, fireEvent, waitFor, act } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('@sistent/sistent', () => ({
  CustomTooltip: ({ children, title }: any) => (
    <div data-testid="tooltip" data-title={String(title)}>
      {children}
    </div>
  ),
  Typography: ({ children, style, variant, ...rest }: any) => (
    <span data-testid="typography" data-variant={variant} style={style} {...rest}>
      {children}
    </span>
  ),
  Box: ({ children, sx }: any) => (
    <div data-testid="box" data-sx={JSON.stringify(sx || {})}>
      {children}
    </div>
  ),
  IconButton: ({ children, onClick, ...rest }: any) => (
    <button data-testid="icon-button" onClick={onClick} {...rest}>
      {children}
    </button>
  ),
  LaunchIcon: () => <svg data-testid="launch-icon" />,
  useTheme: () => ({
    palette: {
      text: { tertiary: 'tertiary', default: 'default' },
    },
  }),
  Grid: ({ children, ...rest }: any) => (
    <div data-testid="grid" {...rest}>
      {children}
    </div>
  ),
}));

vi.mock('../../assets/icons/CopyIcon', () => ({
  default: ({ width, height }: any) => (
    <svg data-testid="copy-icon" data-width={width} data-height={height} />
  ),
}));

import {
  formatDate,
  formatTime,
  formatDateTime,
  FormattedDate,
  FormatId,
  createColumnUiSchema,
  Link,
  LinkFormatters,
  TextWithLinks,
  KeyValue,
  SectionHeading,
  SectionBody,
  ArrayFormatter,
  reorderObjectProperties,
  FormatStructuredData,
} from './index';

describe('formatDate/formatTime/formatDateTime', () => {
  it('formats a date in en-US Month Day, Year', () => {
    const d = new Date('2024-03-15T14:00:00Z');
    expect(formatDate(d)).toMatch(/Mar\s+\d+,\s+2024/);
  });

  it('formats a time as h:m:s', () => {
    const d = new Date('2024-03-15T14:00:00Z');
    // Locale-specific formatting — just assert it contains digits and a separator
    expect(formatTime(d)).toMatch(/\d+:\d+:\d+/);
  });

  it('combines date and time', () => {
    const d = new Date('2024-03-15T14:00:00Z');
    const both = formatDateTime(d);
    expect(both).toContain('2024');
    expect(both).toMatch(/\d+:\d+:\d+/);
  });

  it('renders a placeholder instead of "Invalid Date" for missing or unparsable input', () => {
    for (const bad of [undefined, null, '', 'not-a-date']) {
      expect(formatDate(bad)).toBe('-');
      expect(formatTime(bad)).toBe('-');
      expect(formatDateTime(bad)).toBe('-');
    }
  });
});

describe('FormattedDate', () => {
  it('renders a tooltip containing the full datetime', () => {
    const d = new Date('2024-03-15T14:00:00Z');
    render(<FormattedDate date={d} />);
    const tip = screen.getByTestId('tooltip');
    expect(tip.getAttribute('data-title')).toContain('2024');
  });
});

describe('FormatId', () => {
  let writeTextSpy: ReturnType<typeof vi.fn>;
  let originalClipboard: Clipboard | undefined;

  beforeEach(() => {
    originalClipboard = window.navigator.clipboard;
    writeTextSpy = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(window.navigator, 'clipboard', {
      configurable: true,
      writable: true,
      value: { writeText: writeTextSpy },
    });
  });

  afterEach(() => {
    Object.defineProperty(window.navigator, 'clipboard', {
      configurable: true,
      writable: true,
      value: originalClipboard,
    });
  });

  it('truncates long ids to ~15 chars and shows full id in tooltip', () => {
    render(<FormatId id="abcdefghijklmnopqrstuvwxyz" />);
    expect(screen.getAllByTestId('tooltip')[0].getAttribute('data-title')).toBe(
      'abcdefghijklmnopqrstuvwxyz',
    );
    expect(screen.getByText(/abcdefghij/)).toBeInTheDocument();
  });

  it('writes id to clipboard when the copy button is clicked', async () => {
    render(<FormatId id="abc-xyz" />);

    const button = screen.getByTestId('icon-button');
    // fireEvent avoids userEvent which may re-pierce navigator
    await act(async () => {
      fireEvent.click(button);
    });

    expect(writeTextSpy).toHaveBeenCalledWith('abc-xyz');
  });

  it('shows Copied! only after the clipboard write succeeds', async () => {
    render(<FormatId id="abc-xyz" />);

    fireEvent.click(screen.getByTestId('icon-button'));

    await waitFor(() =>
      expect(screen.getAllByTestId('tooltip')[1].getAttribute('data-title')).toBe('Copied!'),
    );
  });

  it('keeps the Copy tooltip when the clipboard write is rejected', async () => {
    writeTextSpy.mockRejectedValueOnce(new Error('denied'));
    render(<FormatId id="abc-xyz" />);

    fireEvent.click(screen.getByTestId('icon-button'));

    await waitFor(() => expect(writeTextSpy).toHaveBeenCalledWith('abc-xyz'));
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(screen.getAllByTestId('tooltip')[1].getAttribute('data-title')).toBe('Copy');
  });

  it('clears Copied! when a later write rejects before the reset timer', async () => {
    render(<FormatId id="abc-xyz" />);
    const button = screen.getByTestId('icon-button');

    fireEvent.click(button);
    await waitFor(() =>
      expect(screen.getAllByTestId('tooltip')[1].getAttribute('data-title')).toBe('Copied!'),
    );

    writeTextSpy.mockRejectedValueOnce(new Error('denied'));
    fireEvent.click(button);

    await waitFor(() =>
      expect(screen.getAllByTestId('tooltip')[1].getAttribute('data-title')).toBe('Copy'),
    );
  });

  it('ignores an older clipboard promise after a newer click', async () => {
    let resolveFirst!: () => void;
    const firstWrite = new Promise<void>((resolve) => {
      resolveFirst = resolve;
    });
    writeTextSpy
      .mockImplementationOnce(() => firstWrite)
      .mockRejectedValueOnce(new Error('denied'));
    render(<FormatId id="abc-xyz" />);
    const button = screen.getByTestId('icon-button');

    fireEvent.click(button);
    fireEvent.click(button);

    await waitFor(() =>
      expect(screen.getAllByTestId('tooltip')[1].getAttribute('data-title')).toBe('Copy'),
    );
    await act(async () => {
      resolveFirst();
    });
    expect(screen.getAllByTestId('tooltip')[1].getAttribute('data-title')).toBe('Copy');
  });

  it('ignores an older clipboard promise after the id changes', async () => {
    let resolveFirst!: () => void;
    writeTextSpy.mockImplementationOnce(
      () =>
        new Promise<void>((resolve) => {
          resolveFirst = resolve;
        }),
    );
    const { rerender } = render(<FormatId id="abc-xyz" />);

    fireEvent.click(screen.getByTestId('icon-button'));
    rerender(<FormatId id="new-id" />);

    await act(async () => {
      resolveFirst();
    });
    expect(screen.getAllByTestId('tooltip')[1].getAttribute('data-title')).toBe('Copy');
  });

  it('handles object/array as id gracefully', () => {
    const { rerender } = render(<FormatId id={{ a: 1 }} />);
    expect(screen.getByText(/\[object Object\]/)).toBeInTheDocument();
    rerender(<FormatId id={[1, 2]} />);
    expect(screen.getByText(/1,2/)).toBeInTheDocument();
  });

  it('does not write when the id is empty, nullish, or clipboard is unavailable, and handles sync throw', async () => {
    const { rerender } = render(<FormatId id="" />);
    fireEvent.click(screen.getByTestId('icon-button'));
    expect(writeTextSpy).not.toHaveBeenCalled();

    rerender(<FormatId id={undefined as any} />);
    expect(() => fireEvent.click(screen.getByTestId('icon-button'))).not.toThrow();
    expect(writeTextSpy).not.toHaveBeenCalled();

    rerender(<FormatId id="abc-xyz" />);
    Object.defineProperty(window.navigator, 'clipboard', {
      configurable: true,
      writable: true,
      value: undefined,
    });
    fireEvent.click(screen.getByTestId('icon-button'));
    expect(writeTextSpy).not.toHaveBeenCalled();

    Object.defineProperty(window.navigator, 'clipboard', {
      configurable: true,
      writable: true,
      value: {
        writeText: vi.fn(() => {
          throw new Error('blocked');
        }),
      },
    });
    await act(async () => {
      expect(() => fireEvent.click(screen.getByTestId('icon-button'))).not.toThrow();
      await Promise.resolve();
    });
    expect(screen.getAllByTestId('tooltip')[1].getAttribute('data-title')).toBe('Copy');
  });

  it('restarts the reset timer on rapid consecutive copies', async () => {
    vi.useFakeTimers();
    try {
      render(<FormatId id="abc-xyz" />);
      const button = screen.getByTestId('icon-button');
      const copyTooltip = () => screen.getAllByTestId('tooltip')[1].getAttribute('data-title');

      await act(async () => {
        fireEvent.click(button);
      });
      expect(copyTooltip()).toBe('Copied!');

      act(() => {
        vi.advanceTimersByTime(1000);
      });

      await act(async () => {
        fireEvent.click(button);
      });
      expect(copyTooltip()).toBe('Copied!');

      // The first click's timer would have fired by now if it had not been cleared.
      act(() => {
        vi.advanceTimersByTime(1000);
      });
      expect(copyTooltip()).toBe('Copied!');

      act(() => {
        vi.advanceTimersByTime(1000);
      });
      expect(copyTooltip()).toBe('Copy');
    } finally {
      vi.useRealTimers();
    }
  });

  it('clears the pending reset timer on unmount', async () => {
    vi.useFakeTimers();
    try {
      const { unmount } = render(<FormatId id="abc-xyz" />);
      await act(async () => {
        fireEvent.click(screen.getByTestId('icon-button'));
      });
      expect(vi.getTimerCount()).toBeGreaterThan(0);

      unmount();
      expect(vi.getTimerCount()).toBe(0);
    } finally {
      vi.useRealTimers();
    }
  });
});

describe('createColumnUiSchema', () => {
  it('returns column widths floor(12/numCols) for each metadata key', () => {
    const schema = createColumnUiSchema({
      metadata: { a: {}, b: {} },
      numCols: { lg: 3, md: 2 },
    });

    expect(schema.a).toEqual({ lg: 4, md: 6 });
    expect(schema.b).toEqual({ lg: 4, md: 6 });
  });

  it('returns an empty mapping per key when no numCols entries', () => {
    const schema = createColumnUiSchema({ metadata: { a: {} }, numCols: {} });
    expect(schema.a).toEqual({});
  });

  it('skips invalid numCols values', () => {
    const schema = createColumnUiSchema({
      metadata: { a: {} },
      numCols: {
        zero: 0,
        negative: -2,
        fractional: 2.5,
        text: 'x',
        tooBig: 13,
        infinite: Infinity,
        notANumber: NaN,
        valid: 3,
        one: 1,
      },
    });
    expect(schema.a).toEqual({ valid: 4, one: 12 });
  });

  it('returns an empty schema safely for nullish metadata or numCols', () => {
    expect(createColumnUiSchema(undefined as any)).toEqual({});
    expect(createColumnUiSchema(null as any)).toEqual({});
    expect(createColumnUiSchema()).toEqual({});
    expect(createColumnUiSchema({ metadata: null, numCols: { md: 2 } } as any)).toEqual({});
    expect(createColumnUiSchema({ metadata: { a: {} }, numCols: null } as any)).toEqual({});
  });

  it('skips zero, negative, NaN, and non-finite numCols values', () => {
    const schema = createColumnUiSchema({
      metadata: { a: {} },
      numCols: { zero: 0, neg: -2, nan: Number.NaN, str: '2', inf: Number.POSITIVE_INFINITY },
    });
    expect(schema.a).toEqual({});
  });
});

describe('Link / LinkFormatters', () => {
  it('renders an anchor with the supplied href and title', () => {
    render(<Link href="https://example.com" title="example" />);
    const a = screen.getByRole('link', { name: /example/ });
    expect(a).toHaveAttribute('href', 'https://example.com');
    expect(a).toHaveAttribute('target', '_blank');
    expect(a).toHaveAttribute('rel', 'noopener noreferrer');
  });

  it('LinkFormatters.DOC produces a "Doc" titled link', () => {
    const { container } = render(<>{LinkFormatters.DOC.formatter('https://docs.meshery.io/x')}</>);
    expect(container.textContent).toContain('Doc');
  });

  it('LinkFormatters.DEFAULT produces a truncated link title', () => {
    const longUrl = 'https://example.com/very/long/path/that/exceeds/thirty/characters';
    const { container } = render(<>{LinkFormatters.DEFAULT.formatter(longUrl)}</>);
    expect(container.textContent).toContain('...');
    expect(container.textContent).not.toContain('characters');
  });

  it('LinkFormatters.DEFAULT coerces nullish or non-string link values safely', () => {
    const { container } = render(<>{LinkFormatters.DEFAULT.formatter(null as any)}</>);
    const anchor = container.querySelector('a');
    expect(anchor).toHaveAttribute('href', '');
    expect(anchor?.textContent).toBe('');
  });

  it('LinkFormatters.DEFAULT truncates a long link title to 30 characters', () => {
    const url = `https://example.com/${'a'.repeat(80)}`;
    const { container } = render(<>{LinkFormatters.DEFAULT.formatter(url)}</>);
    expect(container.textContent).toHaveLength(30);
    expect(container.textContent?.endsWith('...')).toBe(true);
  });
});

describe('TextWithLinks', () => {
  it('renders plain text when there are no links', () => {
    render(<TextWithLinks text="hello world" />);
    expect(screen.getByText(/hello world/)).toBeInTheDocument();
  });

  it('converts an http URL into a Link element without React key warnings', () => {
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
    try {
      const { container } = render(<TextWithLinks text="see https://docs.meshery.io/x for more" />);
      expect(container.textContent).toContain('Doc');
      const keyWarnings = errorSpy.mock.calls.filter((args) =>
        args.some((arg) => typeof arg === 'string' && arg.toLowerCase().includes('key')),
      );
      expect(keyWarnings).toHaveLength(0);
    } finally {
      errorSpy.mockRestore();
    }
  });

  it('handles nullish input by returning null', () => {
    const { container } = render(<TextWithLinks text={null as any} />);
    expect(container.firstChild).toBeNull();
  });

  it.each([
    [
      'context at https://10.0.0.5:6443, skipping',
      'https://10.0.0.5:6443',
      'https://10.0.0.5:6443',
      ', skipping',
    ],
    [
      'Get "http://localhost:9090/api": refused',
      'http://localhost:9090/api',
      'http://localhost:9090/api',
      '": refused',
    ],
    [
      'see https://example.com/install.',
      'https://example.com/install',
      'https://example.com/install',
      '.',
    ],
    ['see https://example.com/a; next', 'https://example.com/a', 'https://example.com/a', '; next'],
    ['see https://example.com/a!', 'https://example.com/a', 'https://example.com/a', '!'],
    ['is it https://example.com/a?', 'https://example.com/a', 'https://example.com/a', '?'],
    ["check 'https://example.com/a'", 'https://example.com/a', 'https://example.com/a', "'"],
    [
      'docs (https://example.com/a), retry',
      'https://example.com/a',
      'https://example.com/a',
      '), retry',
    ],
    [
      'see https://example.com/a_(b) now',
      'https://example.com/a_(b)',
      'https://example.com/a_(b)',
      ' now',
    ],
    [
      'see (https://example.com/a_(b)).',
      'https://example.com/a_(b)',
      'https://example.com/a_(b)',
      ').',
    ],
    ['see https://example.com/a)(b)', 'https://example.com/a)(b)', 'https://example.com/a)(b)', ''],
    [
      'see https://example.com/a)b(c)',
      'https://example.com/a)b(c)',
      'https://example.com/a)b(c)',
      '',
    ],
    [
      'see https://example.com/a)(b))',
      'https://example.com/a)(b)',
      'https://example.com/a)(b)',
      ')',
    ],
    [
      'see https://example.com/?q=a.b,c now',
      'https://example.com/?q=a.b,c',
      'https://example.com/?q=a.b,c',
      ' now',
    ],
    ['see https://docs.meshery.io/x, more', 'https://docs.meshery.io/x', 'Doc', ', more'],
  ])(
    'keeps sentence punctuation out of the link in "%s"',
    (text, href, linkText, textAfterLink) => {
      render(<TextWithLinks text={text} />);

      const link = screen.getByRole('link');
      expect(link).toHaveAttribute('href', href);
      expect(link.textContent).toBe(linkText);

      const textAfterNodes: string[] = [];
      for (let node = link.nextSibling; node; node = node.nextSibling) {
        textAfterNodes.push(node.textContent ?? '');
      }
      expect(textAfterNodes.join('')).toBe(textAfterLink);
    },
  );

  it('handles undefined / non-string input without crashing', () => {
    const { container } = render(<TextWithLinks text={undefined as any} />);
    expect(container).toBeInTheDocument();
  });

  it('renders multiple links without React key warnings', () => {
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
    try {
      render(<TextWithLinks text="one https://example.com/a two https://docs.meshery.io/b" />);
      const keyWarnings = errorSpy.mock.calls.filter((args) =>
        String(args[0]).includes('unique "key" prop'),
      );
      expect(keyWarnings).toHaveLength(0);
    } finally {
      errorSpy.mockRestore();
    }
  });
});

describe('KeyValue', () => {
  it('renders the key with underscores replaced by spaces', () => {
    render(<KeyValue Key="some_key_here" Value="123" />);
    expect(screen.getByText(/some key here/)).toBeInTheDocument();
  });

  it('handles nullish Key values without throwing and handles nullish Value', () => {
    const { container: container1 } = render(<KeyValue Key={undefined as any} Value="val" />);
    expect(container1.textContent).toContain('val');
    const { container: container2 } = render(<KeyValue Key="x" Value={null as any} />);
    expect(container2.textContent).not.toContain('val');
    expect(container2.firstChild).toBeInTheDocument();
  });

  it('renders the value as-is when it is a React element', () => {
    render(<KeyValue Key="x" Value={<span data-testid="custom-value">CUSTOM</span>} />);
    expect(screen.getByTestId('custom-value')).toBeInTheDocument();
  });

  it('does not crash on a nullish or non-string key', () => {
    const { container } = render(<KeyValue Key={null as any} Value="nullish-key-value" />);
    expect(container.textContent).toContain('nullish-key-value');

    const { container: numericKeyContainer } = render(
      <KeyValue Key={42 as any} Value="numeric-key-value" />,
    );
    expect(numericKeyContainer.textContent).toContain('42');
  });
});

describe('SectionHeading / SectionBody', () => {
  it('renders the heading with its children', () => {
    render(<SectionHeading>My Heading</SectionHeading>);
    expect(screen.getByText('My Heading')).toBeInTheDocument();
  });

  it('SectionBody renders its body text', () => {
    render(<SectionBody body="hello body" />);
    expect(screen.getByText(/hello body/)).toBeInTheDocument();
  });
});

describe('ArrayFormatter', () => {
  it('renders one list item per array element', () => {
    const { container } = render(<ArrayFormatter items={['one', 'two', 'three']} />);
    const lis = container.querySelectorAll('li');
    expect(lis).toHaveLength(3);
  });

  it('renders duplicate items and object arrays without duplicate React key warnings', () => {
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
    try {
      const { container } = render(
        <ArrayFormatter items={['dup', 'dup', { count: 1 }, { count: 2 }] as any} />,
      );
      expect(container.querySelectorAll('li')).toHaveLength(4);
      const keyWarnings = errorSpy.mock.calls.filter((args) => {
        const message = String(args[0]);
        return (
          message.includes('unique "key" prop') ||
          message.includes('Encountered two children with the same key')
        );
      });
      expect(keyWarnings).toHaveLength(0);
    } finally {
      errorSpy.mockRestore();
    }
  });

  it('handles null/undefined items safely without crashing', () => {
    const { container } = render(<ArrayFormatter items={null as any} style={{}} />);
    expect(container.firstChild).toBeNull();
  });

  it('renders a non-array value instead of crashing', () => {
    const { container } = render(<ArrayFormatter items={'solo' as any} />);
    expect(container.textContent).toContain('solo');
  });
});

describe('reorderObjectProperties', () => {
  it('returns an object whose top-level keys are reordered', () => {
    const result = reorderObjectProperties({ b: 2, a: 1, c: 3 }, ['a', 'c']);
    const keys = Object.keys(result);
    expect(keys.slice(0, 2)).toEqual(['a', 'c']);
    expect(keys).toContain('b');
  });

  it('returns the input unchanged for non-objects', () => {
    expect(reorderObjectProperties('hello' as any, [])).toBe('hello');
    expect(reorderObjectProperties(null as any, [])).toBeNull();
  });
});

describe('FormatStructuredData', () => {
  it.each([0, 42, true, false])('renders primitive %s', (value) => {
    render(<FormatStructuredData data={value} />);
    expect(screen.getByText(String(value))).toBeInTheDocument();
  });

  it('renders numeric and boolean object properties, including zero and false', () => {
    render(<FormatStructuredData data={{ count: 0, enabled: false, total: 42, ready: true }} />);
    for (const text of ['count', '0', 'enabled', 'false', 'total', '42', 'ready', 'true']) {
      expect(screen.getByText(text)).toBeInTheDocument();
    }
  });

  it('renders numeric and boolean leaves nested in arrays and objects', () => {
    render(<FormatStructuredData data={{ results: [{ count: 0 }, false] }} />);
    expect(screen.getByText('count')).toBeInTheDocument();
    expect(screen.getByText('0')).toBeInTheDocument();
    expect(screen.getByText('false')).toBeInTheDocument();
  });

  it('passes falsy scalar values to custom property formatters', () => {
    render(
      <FormatStructuredData
        data={{ count: 0, enabled: false }}
        propertyFormatters={{
          count: (value) => <span>Count: {String(value)}</span>,
          enabled: (value) => <span>Enabled: {String(value)}</span>,
        }}
      />,
    );
    expect(screen.getByText('Count: 0')).toBeInTheDocument();
    expect(screen.getByText('Enabled: false')).toBeInTheDocument();
  });

  it('returns null for recursively empty data', () => {
    const { container } = render(
      <FormatStructuredData data={{ nested: [null, undefined, '', {}, []] }} />,
    );
    expect(container.firstChild).toBeNull();
  });

  it('returns null for empty data', () => {
    const { container } = render(<FormatStructuredData data={{}} />);
    expect(container.firstChild).toBeNull();
  });

  it('returns null for null data', () => {
    const { container } = render(<FormatStructuredData data={null as any} />);
    expect(container.firstChild).toBeNull();
  });

  it('renders structured object data with keys as headings', () => {
    const { container } = render(
      <FormatStructuredData data={{ name: 'kubernetes', version: '1.0' }} />,
    );
    expect(container.textContent).toContain('name');
    expect(container.textContent).toContain('kubernetes');
  });

  it('uses propertyFormatters when provided', () => {
    const propertyFormatters = {
      custom_key: (v: any) => <div data-testid="custom-formatter">CUSTOM:{v}</div>,
    };

    render(
      <FormatStructuredData
        data={{ custom_key: 'X', other: 'y' }}
        propertyFormatters={propertyFormatters}
      />,
    );

    expect(screen.getByTestId('custom-formatter')).toHaveTextContent('CUSTOM:X');
  });

  it('renders an array as an ordered list', () => {
    const { container } = render(<FormatStructuredData data={['a', 'b', 'c']} />);
    expect(container.querySelectorAll('li')).toHaveLength(3);
  });
});

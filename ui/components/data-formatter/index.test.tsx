import React from 'react';
import { render, screen, fireEvent, waitFor, act } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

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
  formatLabel,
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

  beforeEach(() => {
    writeTextSpy = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(window.navigator, 'clipboard', {
      configurable: true,
      writable: true,
      value: { writeText: writeTextSpy },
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

  it('does not write when the id is empty or clipboard is unavailable', () => {
    const { rerender } = render(<FormatId id="" />);
    fireEvent.click(screen.getByTestId('icon-button'));
    expect(writeTextSpy).not.toHaveBeenCalled();

    rerender(<FormatId id="abc-xyz" />);
    Object.defineProperty(window.navigator, 'clipboard', {
      configurable: true,
      writable: true,
      value: undefined,
    });
    fireEvent.click(screen.getByTestId('icon-button'));
    expect(writeTextSpy).not.toHaveBeenCalled();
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
    const { container } = render(
      <>{LinkFormatters.DEFAULT.formatter('https://example.com/foo')}</>,
    );
    expect(container.textContent).toContain('example.com');
  });
});

describe('TextWithLinks', () => {
  it('renders plain text when there are no links', () => {
    render(<TextWithLinks text="hello world" />);
    expect(screen.getByText(/hello world/)).toBeInTheDocument();
  });

  it('converts an http URL into a Link element', () => {
    const { container } = render(<TextWithLinks text="see https://docs.meshery.io/x for more" />);
    expect(container.textContent).toContain('Doc');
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
});

describe('formatLabel', () => {
  it('formats camel-case strings into space-separated words', () => {
    expect(formatLabel('camelCase')).toBe('camel Case');
    expect(formatLabel('someKey')).toBe('some Key');
    expect(formatLabel('probableCause')).toBe('probable Cause');
    expect(formatLabel('suggestedRemediation')).toBe('suggested Remediation');
    expect(formatLabel('longDescription')).toBe('long Description');
    expect(formatLabel('ProbableCause')).toBe('Probable Cause');
  });

  it('formats acronyms and acronym boundaries correctly', () => {
    expect(formatLabel('HTTPError')).toBe('HTTP Error');
    expect(formatLabel('XMLHttpResponse')).toBe('XML Http Response');
    expect(formatLabel('APIResponse')).toBe('API Response');
    expect(formatLabel('getURL')).toBe('get URL');
  });

  it('formats mixed alphanumeric strings such as error2Message', () => {
    expect(formatLabel('error2Message')).toBe('error2 Message');
  });

  it('replaces underscores with spaces', () => {
    expect(formatLabel('some_snake_case_key')).toBe('some snake case key');
    expect(formatLabel('error_code_detail')).toBe('error code detail');
  });

  it('returns non-string values unchanged', () => {
    expect(formatLabel(null)).toBeNull();
    expect(formatLabel(undefined)).toBeUndefined();
    expect(formatLabel(123 as any)).toBe(123);
    expect(formatLabel(true as any)).toBe(true);
    const obj = { foo: 'bar' };
    expect(formatLabel(obj as any)).toBe(obj);
    const arr = [1, 2, 3];
    expect(formatLabel(arr as any)).toBe(arr);
    const element = <span>test</span>;
    expect(formatLabel(element as any)).toBe(element);
  });
});

describe('KeyValue', () => {
  it('renders the key with underscores replaced by spaces', () => {
    render(<KeyValue Key="some_key_here" Value="123" />);
    expect(screen.getByText(/some key here/)).toBeInTheDocument();
  });

  it('formats camel-case keys into readable labels', () => {
    render(<KeyValue Key="someKey" Value="123" />);
    expect(screen.getByText(/some Key/)).toBeInTheDocument();
  });

  it('renders the value as-is when it is a React element', () => {
    render(<KeyValue Key="x" Value={<span data-testid="custom-value">CUSTOM</span>} />);
    expect(screen.getByTestId('custom-value')).toBeInTheDocument();
  });
});

describe('SectionHeading / SectionBody', () => {
  it('renders the heading with its children', () => {
    render(<SectionHeading>My Heading</SectionHeading>);
    expect(screen.getByText('My Heading')).toBeInTheDocument();
  });

  it('formats camel-case and acronym children into readable labels', () => {
    render(<SectionHeading>HTTPError</SectionHeading>);
    expect(screen.getByText('HTTP Error')).toBeInTheDocument();
  });

  it('renders non-string children unchanged in SectionHeading', () => {
    render(
      <SectionHeading>
        <span data-testid="custom-child">Child Element</span>
      </SectionHeading>,
    );
    expect(screen.getByTestId('custom-child')).toHaveTextContent('Child Element');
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

import React from 'react';
import { act, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

vi.mock('@sistent/sistent', () => ({
  Typography: ({ children, ...props }: any) => <span {...props}>{children}</span>,
  Grid2: ({ children, ...props }: any) => <div {...props}>{children}</div>,
  Box: ({ children, ...props }: any) => <div {...props}>{children}</div>,
  LaunchIcon: () => <svg data-testid="launch-icon" />,
}));

vi.mock('./error', () => ({
  ErrorMetadataFormatter: ({ metadata }: any) => (
    <div data-testid="error-metadata">{JSON.stringify(metadata)}</div>
  ),
}));

vi.mock('./common', () => ({
  TitleLink: ({ href, children, target }: any) => (
    <a data-testid="title-link" href={href} target={target}>
      {children}
    </a>
  ),
}));

vi.mock('@/constants/common', () => ({
  FALLBACK_MESHERY_IMAGE_PATH: '/fallback.png',
}));

vi.mock('@/utils/fallback', () => ({
  normalizeStaticImagePath: (src: string) => src,
}));

vi.mock('css/icons.styles', () => ({
  iconMedium: {},
  iconSmall: {},
}));

// jsdom doesn't implement fetch by default; provide a stub that always rejects
// so the component falls back to the default image path.
beforeEach(() => {
  (global as any).fetch = vi.fn(() => Promise.reject(new Error('no fetch')));
});

import { ModelImportedSection, ModelImportMessages } from './model_registration';
import { beforeEach } from 'vitest';

describe('ModelImportMessages', () => {
  it('renders the summary heading and message body', () => {
    render(<ModelImportMessages message="All components imported" />);
    const wrapper = screen.getByTestId('ModelImportMessages-Wrapper');
    expect(wrapper).toHaveTextContent(/summary/i);
    expect(wrapper).toHaveTextContent('All components imported');
  });
});

describe('ModelImportedSection', () => {
  it('renders null for non-object input', () => {
    const { container } = render(<ModelImportedSection modelDetails={'not-an-object'} />);
    expect(container).toBeEmptyDOMElement();
  });

  it('renders null for an array (the type guard rejects arrays)', () => {
    const { container } = render(<ModelImportedSection modelDetails={[]} />);
    expect(container).toBeEmptyDOMElement();
  });

  it('renders a MODEL header with a Registry TitleLink for normal models', () => {
    render(
      <ModelImportedSection
        modelDetails={{
          'core-mesh': {
            Components: [
              { DisplayName: 'PodComp', Metadata: 'Pod', Model: 'core-mesh', Version: '1.0.0' },
            ],
            Relationships: [],
            Errors: [],
          },
        }}
      />,
    );

    expect(screen.getByTestId('ModelImportedSection-ModelHeader-core-mesh')).toBeInTheDocument();
    expect(screen.getByText(/MODEL:/)).toBeInTheDocument();
    expect(screen.getByText('core-mesh')).toBeInTheDocument();
    expect(screen.getByTestId('title-link')).toHaveAttribute(
      'href',
      '/settings?settingsCategory=Registry&tab=Models&searchText=core-mesh',
    );
    expect(screen.getByText('PodComp')).toBeInTheDocument();
  });

  it('links to the Registry with the exact model name from a nested page', () => {
    window.history.pushState({}, '', '/management/connections');

    try {
      render(
        <ModelImportedSection
          modelDetails={{
            'R&D mesh #2': { Components: [], Relationships: [], Errors: [] },
          }}
        />,
      );

      const { pathname, searchParams } = new URL(
        (screen.getByTestId('title-link') as HTMLAnchorElement).href,
      );
      expect(pathname).toBe('/settings');
      expect(searchParams.get('tab')).toBe('Models');
      expect(searchParams.get('searchText')).toBe('R&D mesh #2');
    } finally {
      window.history.pushState({}, '', '/');
    }
  });

  it('renders FILE NAME header with no TitleLink for yaml/yml/json entity files', () => {
    render(
      <ModelImportedSection
        modelDetails={{
          'design.yaml': {
            Components: [],
            Relationships: [],
            Errors: [],
          },
        }}
      />,
    );

    expect(screen.getByText(/FILE NAME:/)).toBeInTheDocument();
    expect(screen.queryByTestId('title-link')).not.toBeInTheDocument();
  });

  it('renders relationship sections with FROM / TO information', () => {
    render(
      <ModelImportedSection
        modelDetails={{
          'foo-mesh': {
            Components: [],
            Relationships: [
              {
                Kind: 'edge',
                Subtype: 'network',
                RelationshipType: 'tcp',
                Selectors: [
                  {
                    allow: {
                      from: [{ kind: 'pod' }],
                      to: [{ kind: 'service' }],
                    },
                  },
                ],
              },
            ],
            Errors: [],
          },
        }}
      />,
    );

    expect(screen.getByText('FROM')).toBeInTheDocument();
    expect(screen.getByText('TO')).toBeInTheDocument();
    expect(screen.getByText('pod')).toBeInTheDocument();
    expect(screen.getByText('service')).toBeInTheDocument();
    expect(screen.getByText(/Kind of edge, sub type network and type tcp/i)).toBeInTheDocument();
  });

  it('renders an error summary for failed imports of normal models', () => {
    render(
      <ModelImportedSection
        modelDetails={{
          'broken-model': {
            Components: [],
            Relationships: [],
            Errors: [
              {
                name: ['broken-model', 'broken-model'],
                entityType: ['component', 'component'],
                error: { Code: 'E1' },
              } as any,
            ],
          },
        }}
      />,
    );

    expect(
      screen.getByText(/Import did not occur for 2 entities of type component\./),
    ).toBeInTheDocument();
    expect(screen.getByTestId('error-metadata')).toHaveTextContent('"Code":"E1"');
  });

  it('renders a file-import error block for yaml/json file errors', () => {
    render(
      <ModelImportedSection
        modelDetails={{
          'broken.yaml': {
            Components: [],
            Relationships: [],
            Errors: [
              {
                name: ['broken.yaml'],
                entityType: ['component'],
                error: { Code: 'E2' },
              } as any,
            ],
          },
        }}
      />,
    );

    expect(
      screen.getByText(/Import process for file broken\.yaml encountered error/),
    ).toBeInTheDocument();
    expect(screen.getByTestId('error-metadata')).toHaveTextContent('"Code":"E2"');
  });

  it('uses plural COMPONENTS heading when there is more than one component', () => {
    render(
      <ModelImportedSection
        modelDetails={{
          'multi-model': {
            Components: [
              { DisplayName: 'C1', Metadata: 'Pod', Model: 'multi-model' },
              { DisplayName: 'C2', Metadata: 'Service', Model: 'multi-model' },
            ],
            Relationships: [],
            Errors: [],
          },
        }}
      />,
    );

    expect(screen.getByText('COMPONENTS:')).toBeInTheDocument();
    expect(screen.getByText('C1')).toBeInTheDocument();
    expect(screen.getByText('C2')).toBeInTheDocument();
  });

  it('probes component icon URLs only once when model and kind are unchanged across re-renders', async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true });
    (global as any).fetch = fetchMock;

    const makeDetails = () => ({
      'core-mesh': {
        Components: [
          { DisplayName: 'PodComp', Metadata: 'Pod', Model: 'core-mesh', Version: '1.0.0' },
        ],
        Relationships: [],
        Errors: [],
      },
    });

    const { rerender } = render(<ModelImportedSection modelDetails={makeDetails()} />);

    await waitFor(() => {
      expect(screen.getByAltText('PodComp')).toHaveAttribute(
        'src',
        '/ui/public/static/img/meshmodels/core-mesh/color/pod-color.svg',
      );
    });

    // Parent re-renders with identical modelname and kind must not restart the probe loop.
    rerender(<ModelImportedSection modelDetails={makeDetails()} />);
    rerender(<ModelImportedSection modelDetails={makeDetails()} />);

    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock).toHaveBeenCalledWith(
      '/ui/public/static/img/meshmodels/core-mesh/color/pod-color.svg',
      expect.objectContaining({ signal: expect.any(AbortSignal) }),
    );
  });

  it('aborts in-flight icon fetch and stops probing remaining candidates on unmount', async () => {
    let resolveFirst!: (value: { ok: boolean }) => void;
    let firstSignal: AbortSignal | undefined;

    const fetchMock = vi.fn((_url: string, init?: RequestInit) => {
      if (fetchMock.mock.calls.length === 1) {
        firstSignal = init?.signal;
        return new Promise<{ ok: boolean }>((resolve) => {
          resolveFirst = resolve;
        });
      }
      return Promise.resolve({ ok: false });
    });
    (global as any).fetch = fetchMock;

    const { unmount } = render(
      <ModelImportedSection
        modelDetails={{
          'missing-mesh': {
            Components: [{ DisplayName: 'Widget', Metadata: 'Widget', Model: 'missing-mesh' }],
            Relationships: [],
            Errors: [],
          },
        }}
      />,
    );

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(firstSignal).toBeDefined();
    expect(firstSignal?.aborted).toBe(false);

    unmount();
    expect(firstSignal?.aborted).toBe(true);

    await act(async () => {
      resolveFirst({ ok: false });
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('aborts previous probe and ignores stale response when model or kind changes', async () => {
    const pending = new Map<
      string,
      { resolve: (value: { ok: boolean }) => void; signal?: AbortSignal }
    >();

    (global as any).fetch = vi.fn((url: string, init?: RequestInit) => {
      return new Promise<{ ok: boolean }>((resolve) => {
        pending.set(url, { resolve, signal: init?.signal });
      });
    });

    const urlA = '/ui/public/static/img/meshmodels/model-a/color/kinda-color.svg';
    const urlB = '/ui/public/static/img/meshmodels/model-b/color/kindb-color.svg';

    const { rerender } = render(
      <ModelImportedSection
        modelDetails={{
          m: {
            Components: [{ DisplayName: 'Item', Metadata: 'KindA', Model: 'model-a' }],
            Relationships: [],
            Errors: [],
          },
        }}
      />,
    );

    expect(pending.get(urlA)?.signal?.aborted).toBe(false);

    rerender(
      <ModelImportedSection
        modelDetails={{
          m: {
            Components: [{ DisplayName: 'Item', Metadata: 'KindB', Model: 'model-b' }],
            Relationships: [],
            Errors: [],
          },
        }}
      />,
    );

    expect(pending.get(urlA)?.signal?.aborted).toBe(true);

    await act(async () => {
      pending.get(urlB)!.resolve({ ok: true });
      await Promise.resolve();
    });

    await waitFor(() => {
      expect(screen.getByAltText('Item')).toHaveAttribute('src', urlB);
    });

    // Late resolution from the superseded probe must not overwrite the current icon.
    await act(async () => {
      pending.get(urlA)!.resolve({ ok: true });
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(screen.getByAltText('Item')).toHaveAttribute('src', urlB);
  });

  it('resets the icon to the fallback when model or kind changes and all new candidates miss', async () => {
    const urlA = '/ui/public/static/img/meshmodels/model-a/color/kinda-color.svg';
    (global as any).fetch = vi.fn((url: string) => Promise.resolve({ ok: url === urlA }));

    const { rerender } = render(
      <ModelImportedSection
        modelDetails={{
          m: {
            Components: [{ DisplayName: 'Item', Metadata: 'KindA', Model: 'model-a' }],
            Relationships: [],
            Errors: [],
          },
        }}
      />,
    );

    await waitFor(() => {
      expect(screen.getByAltText('Item')).toHaveAttribute('src', urlA);
    });

    rerender(
      <ModelImportedSection
        modelDetails={{
          m: {
            Components: [{ DisplayName: 'Item', Metadata: 'KindB', Model: 'model-b' }],
            Relationships: [],
            Errors: [],
          },
        }}
      />,
    );

    await waitFor(() => {
      expect(screen.getByAltText('Item')).toHaveAttribute('src', '/fallback.png');
    });

    // Confirm all four fallback candidates for model-b were attempted before settling on fallback.
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    expect((global as any).fetch).toHaveBeenCalledTimes(5);
    expect(screen.getByAltText('Item')).toHaveAttribute('src', '/fallback.png');
  });
});

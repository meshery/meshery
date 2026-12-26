import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const dispatch = vi.fn();
const notify = vi.fn();

let mockGetUserQuery: any = {
  data: undefined,
  isSuccess: false,
  isError: false,
  error: undefined,
};
let mockProviderCapabilities: any = { providerUrl: 'https://provider.test' };

vi.mock('react-redux', () => ({
  useDispatch: () => dispatch,
  useSelector: (selector: any) =>
    selector({ ui: { providerCapabilities: mockProviderCapabilities } }),
}));

vi.mock('@/rtk-query/user', () => ({
  useGetLoggedInUserQuery: () => mockGetUserQuery,
}));

vi.mock('@/store/slices/mesheryUi', () => ({
  updateUser: (payload: any) => ({ type: 'mesheryUi/updateUser', payload }),
}));

vi.mock('@/utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

vi.mock('lib/event-types', () => ({
  EVENT_TYPES: { ERROR: { type: 'error' } },
}));

const ExtensionPointSchemaValidator = vi.fn((type: string) => (input: any) => input ?? []);

vi.mock('../utils/ExtensionPointSchemaValidator', () => ({
  default: (type: string) => ExtensionPointSchemaValidator(type),
}));

vi.mock('next/link', () => ({
  default: ({ href, children, ...props }: any) => (
    <a data-testid="next-link" href={href} {...props}>
      {children}
    </a>
  ),
}));

vi.mock('@sistent/sistent', () => ({
  Avatar: ({ src, sx, imgProps }: any) => (
    <img
      data-testid="avatar"
      src={src || ''}
      data-size={JSON.stringify(sx || {})}
      data-referrer={imgProps?.referrerPolicy}
    />
  ),
  Button: ({ children, variant, color, ...props }: any) => (
    <button data-testid="button" data-variant={variant} data-color={color} {...props}>
      {children}
    </button>
  ),
  NoSsr: ({ children }: any) => <>{children}</>,
}));

vi.mock('./layout/Header/Header.styles', () => ({
  IconButtonAvatar: ({ children, onClick, color, 'aria-haspopup': hasPopup }: any) => (
    <button
      data-testid="icon-button-avatar"
      data-color={color}
      aria-haspopup={hasPopup}
      onClick={onClick}
    >
      {children}
    </button>
  ),
}));

import UserProvider from './User';

const setWindowLocation = (href: string) => {
  // jsdom: replace window.location with a stub whose setter captures string
  // assignments (e.g. `window.location = profileUrl`) into the .href getter.
  // This lets tests assert via window.location.href regardless of whether
  // the source writes to .location directly or to .location.href.
  let current = href;
  const stub: any = {
    get href() {
      return current;
    },
    set href(v: string) {
      current = String(v);
    },
    get origin() {
      try {
        return new URL(current).origin;
      } catch {
        return '';
      }
    },
    get pathname() {
      try {
        return new URL(current).pathname;
      } catch {
        return '';
      }
    },
    get search() {
      try {
        return new URL(current).search;
      } catch {
        return '';
      }
    },
    get hash() {
      try {
        return new URL(current).hash;
      } catch {
        return '';
      }
    },
    toString() {
      return current;
    },
  };
  Object.defineProperty(window, 'location', {
    configurable: true,
    set(v: any) {
      if (typeof v === 'string') {
        current = v;
      } else if (v && typeof v.href === 'string') {
        current = v.href;
      }
    },
    get() {
      return stub;
    },
  });
};

describe('User component', () => {
  beforeEach(() => {
    dispatch.mockClear();
    notify.mockClear();
    ExtensionPointSchemaValidator.mockClear();
    mockGetUserQuery = {
      data: undefined,
      isSuccess: false,
      isError: false,
      error: undefined,
    };
    mockProviderCapabilities = { providerUrl: 'https://provider.test' };
    setWindowLocation('http://localhost:9081/app');
  });

  it('renders an avatar button for a logged-in user', () => {
    mockGetUserQuery = {
      data: { status: 'authenticated', avatarUrl: 'https://cdn.test/me.png' },
      isSuccess: true,
      isError: false,
      error: undefined,
    };

    render(<UserProvider color="primary" />);

    expect(screen.getByTestId('profile-button')).toBeInTheDocument();
    expect(screen.getByTestId('avatar')).toHaveAttribute('src', 'https://cdn.test/me.png');
  });

  it('sends a relative Sign In ref that keeps mode=design', () => {
    setWindowLocation('https://kanvas.new/extension/meshmap?mode=design#canvas');
    mockGetUserQuery = {
      data: { status: 'anonymous', id: 'anon-1' },
      isSuccess: true,
      isError: false,
      error: undefined,
    };

    render(<UserProvider />);

    const link = screen.getByTestId('next-link') as HTMLAnchorElement;
    const href = link.getAttribute('href') || '';
    const ref = new URL(href).searchParams.get('ref');
    expect(ref).toBeTruthy();
    expect(atob(ref as string)).toBe('/extension/meshmap?mode=design#canvas');
  });

  // btoa emits standard base64. An unencoded '+' in a query value decodes back
  // to a space, so the server's ref no longer parses as base64 and the user
  // silently lands on '/'. A tilde in the page URL is enough to produce one.
  it('encodes Sign In query values so a base64 plus survives the round trip', async () => {
    const pageUrl = '/extension/meshmap?mode=design&n=xx~';
    document.cookie = 'meshery_login_state=; path=/; max-age=0';
    setWindowLocation(`https://kanvas.new${pageUrl}`);
    mockGetUserQuery = {
      data: { status: 'anonymous', id: 'anon-1' },
      isSuccess: true,
      isError: false,
      error: undefined,
    };

    render(<UserProvider />);

    const href = screen.getByTestId('next-link').getAttribute('href') || '';
    // Pre-condition: this page really does produce a '+' in the base64.
    expect(btoa(pageUrl)).toContain('+');

    const params = new URL(href).searchParams;
    expect(atob(params.get('ref') as string)).toBe(pageUrl);
    // The source callback carries the one-shot login state that binds this
    // sign-in to the browser; the same value must be in the state cookie
    // TokenHandler checks on the callback.
    const source = new URL(atob(params.get('source') as string));
    expect(source.origin + source.pathname).toBe('https://kanvas.new/api/user/token');
    const state = source.searchParams.get('state');
    expect(state).toBeTruthy();
    // The cookie is written on Sign In activation, not during render, so a
    // merely-rendered page holds no live login state.
    expect(document.cookie).not.toContain('meshery_login_state=');
    await userEvent.setup().click(screen.getByTestId('next-link'));
    expect(document.cookie).toContain(`meshery_login_state=${state}`);
    expect(params.get('anonymousUserID')).toBe('anon-1');
  });

  // Middle-click fires auxclick, not click; the state cookie must still be
  // written or the callback in the new tab is rejected.
  it('writes the login state cookie on middle-click Sign In', () => {
    document.cookie = 'meshery_login_state=; path=/; max-age=0';
    mockGetUserQuery = {
      data: { status: 'anonymous', id: 'anon-1' },
      isSuccess: true,
      isError: false,
      error: undefined,
    };

    render(<UserProvider />);

    const href = screen.getByTestId('next-link').getAttribute('href') || '';
    const source = new URL(atob(new URL(href).searchParams.get('source') as string));
    const state = source.searchParams.get('state');
    expect(state).toBeTruthy();
    expect(document.cookie).not.toContain('meshery_login_state=');
    fireEvent(
      screen.getByTestId('next-link'),
      new MouseEvent('auxclick', { bubbles: true, button: 1 }),
    );
    expect(document.cookie).toContain(`meshery_login_state=${state}`);
  });

  it('renders a Sign In button when the user is anonymous', () => {
    mockGetUserQuery = {
      data: { status: 'anonymous', id: 'anon-1' },
      isSuccess: true,
      isError: false,
      error: undefined,
    };

    render(<UserProvider />);

    expect(screen.getByTestId('sign-in-button')).toBeInTheDocument();
    const link = screen.getByTestId('next-link') as HTMLAnchorElement;
    expect(link.getAttribute('href')).toContain('https://provider.test');
    expect(link.getAttribute('href')).toContain('anonymousUserID=anon-1');
  });

  it('dispatches updateUser on successful login', async () => {
    mockGetUserQuery = {
      data: { status: 'authenticated', id: 'u-1' },
      isSuccess: true,
      isError: false,
      error: undefined,
    };

    render(<UserProvider />);

    await waitFor(() =>
      expect(dispatch).toHaveBeenCalledWith({
        type: 'mesheryUi/updateUser',
        payload: { user: { status: 'authenticated', id: 'u-1' } },
      }),
    );
  });

  it('calls notify on getUser error', async () => {
    mockGetUserQuery = {
      data: undefined,
      isSuccess: false,
      isError: true,
      error: { data: 'oops' },
    };

    render(<UserProvider />);

    await waitFor(() => expect(notify).toHaveBeenCalled());
    const [payload] = notify.mock.calls[0];
    expect(payload.message).toBe('Error fetching user');
    expect(payload.details).toBe('oops');
  });

  it('deduplicates error notifications for the same error across rerenders and resets after success', async () => {
    const firstError = { data: 'transient-failure' };
    mockGetUserQuery = {
      data: undefined,
      isSuccess: false,
      isError: true,
      error: firstError,
    };

    const { rerender } = render(<UserProvider color="primary" />);

    await waitFor(() => expect(notify).toHaveBeenCalledTimes(1));

    // Rerender with the same error reference (e.g., sibling state/prop update): must not re-notify.
    rerender(<UserProvider color="secondary" />);
    await waitFor(() => expect(notify).toHaveBeenCalledTimes(1));

    // A distinct new error object reference notifies again.
    const secondError = { data: 'second-failure' };
    mockGetUserQuery = {
      data: undefined,
      isSuccess: false,
      isError: true,
      error: secondError,
    };
    rerender(<UserProvider color="secondary" />);
    await waitFor(() => expect(notify).toHaveBeenCalledTimes(2));
    expect(notify.mock.calls[1][0].details).toBe('second-failure');

    // A successful fetch resets lastNotifiedErrorRef so a subsequent error (even
    // with an identical object reference) notifies again.
    mockGetUserQuery = {
      data: { status: 'authenticated', id: 'u-1' },
      isSuccess: true,
      isError: false,
      error: undefined,
    };
    rerender(<UserProvider color="secondary" />);
    await waitFor(() => expect(dispatch).toHaveBeenCalled());

    mockGetUserQuery = {
      data: undefined,
      isSuccess: false,
      isError: true,
      error: secondError,
    };
    rerender(<UserProvider color="secondary" />);
    await waitFor(() => expect(notify).toHaveBeenCalledTimes(3));
    expect(notify.mock.calls[2][0].details).toBe('second-failure');
  });

  it('opens profile URL in a new tab when avatar is clicked', async () => {
    const user = userEvent.setup();
    const mockOpen = vi.fn();
    window.open = mockOpen;

    mockGetUserQuery = {
      data: { status: 'authenticated' },
      isSuccess: true,
      isError: false,
      error: undefined,
    };
    mockProviderCapabilities = {
      providerUrl: 'https://provider.test',
      extensions: {
        account: [{ title: 'Cloud Account', href: 'https://cloud.test/profile' }],
      },
    };

    render(<UserProvider />);

    // Trigger a re-render of the providerCapabilities effect.
    await waitFor(() => expect(ExtensionPointSchemaValidator).toHaveBeenCalledWith('account'));

    await user.click(screen.getByTestId('icon-button-avatar'));
    expect(mockOpen).toHaveBeenCalledWith(
      'https://cloud.test/profile',
      '_blank',
      'noopener,noreferrer',
    );
  });

  it('shows a warning when no profile URL is present', async () => {
    const user = userEvent.setup();
    mockGetUserQuery = {
      data: { status: 'authenticated' },
      isSuccess: true,
      isError: false,
      error: undefined,
    };
    // no extensions.account → profileUrl will be undefined
    mockProviderCapabilities = {
      providerUrl: 'https://provider.test',
    };

    render(<UserProvider />);

    await user.click(screen.getByTestId('icon-button-avatar'));
    await waitFor(() => expect(notify).toHaveBeenCalled());
    const [payload] = notify.mock.calls[0];
    expect(payload.message).toBe('Please log in to access this profile');
  });
});

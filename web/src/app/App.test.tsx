import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http as raw } from 'msw';
import { describe, expect, it } from 'vitest';

import { activityIs, server, signedIn, signedOut } from '../test/server';
import { App } from './App';

function at(path: string) {
  window.history.pushState({}, '', path);
  render(<App />);
}

// The logo follows the theme without script: a source for the dark scheme.
function expectLogo() {
  const logo = screen.getByRole('img', { name: 'Tallyfin' });
  expect(logo.getAttribute('src')).toContain('logo-light');
  const dark = logo.parentElement?.querySelector('source');
  expect(dark?.getAttribute('media')).toBe('(prefers-color-scheme: dark)');
  expect(dark?.getAttribute('srcset')).toContain('logo-dark');
}

describe('the application', () => {
  it('shows the sign-in page with the logo to someone not signed in', async () => {
    server.use(signedOut());

    at('/');

    expect(await screen.findByRole('heading', { name: 'Sign in' })).toBeInTheDocument();
    expectLogo();
    expect(screen.queryByRole('navigation')).not.toBeInTheDocument();
  });

  it('shows the shell with the logo and navigation to someone signed in', async () => {
    server.use(signedIn(), activityIs());

    at('/');

    expect(await screen.findByRole('navigation', { name: 'Main' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Activity' })).toHaveAttribute('aria-current', 'page');
    expect(screen.getByRole('heading', { name: 'Activity' })).toBeInTheDocument();
    expect(screen.getByRole('main')).toBeInTheDocument();
    expectLogo();
  });

  // A new install has no account: the server refuses even /api/v1/me.
  it('shows the setup page with the logo before the owner account exists', async () => {
    server.use(
      raw.get('http://tallyfin.test/api/v1/me', () => HttpResponse.json({ code: 'setup_required', requestId: 'r3' }, { status: 409 })),
    );

    at('/');

    expect(await screen.findByRole('heading', { name: 'Set up Tallyfin' })).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expectLogo();
  });

  it('says that an address leads nowhere', async () => {
    server.use(signedIn(), activityIs());

    at('/no/such/page');

    expect(await screen.findByRole('heading', { name: 'Page not found' })).toBeInTheDocument();
  });

  it('says that the server did not answer, and tries again', async () => {
    server.use(
      raw.get('http://tallyfin.test/api/v1/me', () => HttpResponse.json({ code: 'internal', requestId: 'r7' }, { status: 500 })),
    );
    at('/');
    expect(await screen.findByRole('alert')).toHaveTextContent('Reference: r7');

    server.use(signedIn(), activityIs());
    await userEvent.click(screen.getByRole('button', { name: 'Try again' }));

    expect(await screen.findByRole('navigation', { name: 'Main' })).toBeInTheDocument();
  });
});

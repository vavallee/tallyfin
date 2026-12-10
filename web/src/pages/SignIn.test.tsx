import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http as raw } from 'msw';
import { describe, expect, it } from 'vitest';

import { App } from '../app/App';
import { activityIs, server, signedIn, signedOut } from '../test/server';

const url = (path: string) => `http://tallyfin.test${path}`;

async function fill(name: string, password: string) {
  window.history.pushState({}, '', '/');
  render(<App />);
  await userEvent.type(await screen.findByLabelText('Username'), name);
  await userEvent.type(screen.getByLabelText('Password'), password);
  await userEvent.click(screen.getByRole('button', { name: 'Sign in' }));
}

describe('signing in', () => {
  it('offers the one method there is, and shows the application after it', async () => {
    const sent: unknown[] = [];
    server.use(
      signedOut(),
      activityIs(),
      raw.post(url('/api/v1/auth/sign-in'), async ({ request }) => {
        sent.push(await request.json());
        server.use(signedIn());
        return HttpResponse.json({ csrfToken: 'csrf-token' });
      }),
    );

    await fill('ada', 'a long password');

    expect(await screen.findByRole('navigation', { name: 'Main' })).toBeInTheDocument();
    expect(sent).toEqual([{ username: 'ada', password: 'a long password' }]);
  });

  it.each([
    [401, 'The username or password is wrong.'],
    [429, 'Too many attempts. Wait a while, then try again.'],
    [500, 'Signing in did not work.'],
  ])('says what happened on a %i', async (status, message) => {
    server.use(
      signedOut(),
      raw.post(url('/api/v1/auth/sign-in'), () => HttpResponse.json({ code: 'x' }, { status })),
    );

    await fill('ada', 'wrong');

    expect(await screen.findByRole('alert')).toHaveTextContent(message);
  });

  it('signs out from the header', async () => {
    const csrf: (string | null)[] = [];
    server.use(
      signedIn(),
      activityIs(),
      raw.post(url('/api/v1/auth/sign-out'), ({ request }) => {
        csrf.push(request.headers.get('X-CSRF-Token'));
        server.use(signedOut());
        return new HttpResponse(null, { status: 204 });
      }),
    );
    window.history.pushState({}, '', '/');
    render(<App />);

    await userEvent.click(await screen.findByRole('button', { name: 'Sign out' }));

    expect(await screen.findByRole('heading', { name: 'Sign in' })).toBeInTheDocument();
    expect(csrf).toEqual(['csrf-token']);
  });
});

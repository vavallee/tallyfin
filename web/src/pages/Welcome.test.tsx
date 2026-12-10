import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http as raw } from 'msw';
import { describe, expect, it } from 'vitest';

import { App } from '../app/App';
import { activityIs, server, signedIn } from '../test/server';

const url = (path: string) => `http://tallyfin.test${path}`;
const notSetUp = () => raw.get(url('/api/v1/me'), () => HttpResponse.json({ code: 'setup_required' }, { status: 409 }));

async function submitOwner() {
  window.history.pushState({}, '', '/');
  render(<App />);
  await userEvent.type(await screen.findByLabelText('Setup token'), 'tok');
  await userEvent.type(screen.getByLabelText('Username'), 'ada');
  await userEvent.type(screen.getByLabelText('Password'), 'a long password');
  await userEvent.click(screen.getByRole('button', { name: 'Create the owner account' }));
}

async function submitServer() {
  await userEvent.type(await screen.findByLabelText('Server address'), 'http://jellyfin.example:8096');
  await userEvent.type(screen.getByLabelText('API key'), 'key');
  await userEvent.click(screen.getByRole('button', { name: 'Test and add the server' }));
}

describe('setting up', () => {
  it('creates the owner, adds the first server and leads to the activity page', async () => {
    const sent: [string, unknown][] = [];
    const record = async (request: Request) => sent.push([new URL(request.url).pathname, await request.json()]);
    server.use(
      notSetUp(),
      activityIs(),
      raw.post(url('/api/v1/setup'), async ({ request }) => {
        await record(request);
        return HttpResponse.json({ accountId: 1 }, { status: 201 });
      }),
      raw.post(url('/api/v1/auth/sign-in'), async ({ request }) => {
        await record(request);
        server.use(signedIn());
        return HttpResponse.json({ csrfToken: 'csrf-token' });
      }),
      raw.post(url('/api/v1/servers'), async ({ request }) => {
        await record(request);
        return HttpResponse.json(
          { serverName: 'home', version: '10.11.0', warnings: ['plaintext_to_public_address'] },
          { status: 201 },
        );
      }),
    );

    await submitOwner();
    expect(window.location.pathname).toBe('/welcome');
    await submitServer();

    expect(await screen.findByText('Connected to home (Jellyfin 10.11.0).')).toBeInTheDocument();
    expect(screen.getByRole('alert')).toHaveTextContent('without encryption');
    expect(sent).toEqual([
      ['/api/v1/setup', { setupToken: 'tok', username: 'ada', password: 'a long password' }],
      ['/api/v1/auth/sign-in', { username: 'ada', password: 'a long password' }],
      ['/api/v1/servers', { url: 'http://jellyfin.example:8096', apiKey: 'key' }],
    ]);
    await userEvent.click(screen.getByRole('link', { name: 'Go to activity' }));
    expect(await screen.findByText('Nothing is playing.')).toBeInTheDocument();
  });

  it('says why the owner could not be created', async () => {
    server.use(
      notSetUp(),
      raw.post(url('/api/v1/setup'), () =>
        HttpResponse.json({ code: 'setup_token_invalid', detail: 'The setup token is not the one printed.' }, { status: 403 }),
      ),
    );

    await submitOwner();

    expect(await screen.findByRole('alert')).toHaveTextContent('The setup token is not the one printed.');
  });

  it('keeps the form when the server cannot be added, and can be skipped', async () => {
    server.use(
      signedIn(),
      activityIs(),
      raw.post(url('/api/v1/servers'), () =>
        HttpResponse.json({ code: 'x', detail: 'The server refused the key.' }, { status: 422 }),
      ),
    );
    window.history.pushState({}, '', '/welcome');
    render(<App />);

    await submitServer();

    expect(await screen.findByRole('alert')).toHaveTextContent('The server refused the key.');
    expect(screen.getByLabelText('API key')).toHaveAttribute('type', 'password');
    await userEvent.click(screen.getByRole('link', { name: 'Skip for now' }));
    expect(await screen.findByText('Nothing is playing.')).toBeInTheDocument();
  });
});

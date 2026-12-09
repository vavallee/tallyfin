import { http as raw, HttpResponse } from 'msw';
import { describe, expect, it } from 'vitest';

import { server, signedIn } from '../test/server';
import { ApiError, client, currentAccount, unwrap } from './client';

function recording() {
  const seen: { method: string; csrf: string | null }[] = [];
  server.use(
    raw.all('http://tallyfin.test/api/v1/auth/sign-out', ({ request }) => {
      seen.push({ method: request.method, csrf: request.headers.get('X-CSRF-Token') });
      return new HttpResponse(null, { status: 204 });
    }),
  );
  return seen;
}

describe('the API client', () => {
  it('sends the CSRF token of the session with a change', async () => {
    const seen = recording();
    server.use(signedIn());

    await currentAccount();
    await client.POST('/api/v1/auth/sign-out');

    expect(seen).toEqual([{ method: 'POST', csrf: 'csrf-token' }]);
  });

  it('answers null for who is signed in when no one is', async () => {
    server.use(
      raw.get('http://tallyfin.test/api/v1/me', () =>
        HttpResponse.json({ status: 401, code: 'authentication_required' }, { status: 401 }),
      ),
    );

    await expect(currentAccount()).resolves.toBeNull();
  });

  it('throws the problem the server described', async () => {
    server.use(
      raw.get('http://tallyfin.test/api/v1/system/info', () =>
        HttpResponse.json(
          { status: 503, code: 'not_ready', requestId: 'r9' },
          { status: 503, headers: { 'Content-Type': 'application/problem+json' } },
        ),
      ),
    );

    const failed = unwrap(client.GET('/api/v1/system/info'));

    await expect(failed).rejects.toBeInstanceOf(ApiError);
    await expect(failed).rejects.toMatchObject({ status: 503, code: 'not_ready', requestId: 'r9' });
  });

  it('throws for an error that is not a problem document', async () => {
    server.use(raw.get('http://tallyfin.test/api/v1/system/info', () => new HttpResponse('bad gateway', { status: 502 })));

    await expect(unwrap(client.GET('/api/v1/system/info'))).rejects.toMatchObject({ status: 502, code: 'unknown' });
  });
});

// Mocks of the API, typed by the OpenAPI document: a handler that answers what
// the document does not promise fails the type check.
import { setupServer } from 'msw/node';
import { createOpenApiHttp } from 'openapi-msw';

import type { components, paths } from '../api/schema.gen';

export const http = createOpenApiHttp<paths>({ baseUrl: 'http://tallyfin.test' });

export const me: components['schemas']['Me'] = {
  accountId: 1,
  role: 'admin',
  owner: true,
  method: 'session',
  scopes: [],
  csrfToken: 'csrf-token',
  routes: [],
};

export const signedIn = () => http.get('/api/v1/me', ({ response }) => response(200).json(me));

export const signedOut = () =>
  http.get('/api/v1/me', ({ response }) =>
    response(401).json(
      { type: 'about:blank', title: 'Unauthorized', status: 401, code: 'authentication_required', requestId: 'r1' },
      { headers: { 'Content-Type': 'application/problem+json' } },
    ),
  );

export const server = setupServer();

export type Activity = components['schemas']['Activity'];

export const activityIs = (...items: Activity[]) =>
  http.get('/api/v1/activity', ({ response }) => response(200).json({ items }));

export const signedInAs = (role: 'admin' | 'viewer' | 'user') =>
  http.get('/api/v1/me', ({ response }) => response(200).json({ ...me, role }));

export type Play = components['schemas']['Play'];
export type PlayDetail = components['schemas']['PlayDetail'];

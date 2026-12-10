// The client of the API, typed by the OpenAPI document (schema.gen.ts is
// generated from it with `npm run openapi`).
import createClient from 'openapi-fetch';

import type { components, paths } from './schema.gen';

export type Account = components['schemas']['Me'];

const CSRF_HEADER = 'X-CSRF-Token';
const SAFE = new Set(['GET', 'HEAD', 'OPTIONS']);

// The token of the session cookie, from /api/v1/me. Held in memory only.
let csrfToken = '';

export function resetCsrfToken(): void {
  csrfToken = '';
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    readonly requestId: string,
    // What the server says about it, in English.
    readonly detail = '',
  ) {
    super(`${status} ${code}`);
    this.name = 'ApiError';
  }
}

export const client = createClient<paths>({
  baseUrl: window.location.origin,
  credentials: 'same-origin',
  // Looked up at each call, so that a test's interception is used.
  fetch: (request) => globalThis.fetch(request),
});

client.use({
  onRequest({ request }) {
    if (!SAFE.has(request.method) && csrfToken) request.headers.set(CSRF_HEADER, csrfToken);
    return request;
  },
});

interface Answer<T> {
  data?: T;
  error?: unknown;
  response: Response;
}

function field(problem: unknown, name: string): string | undefined {
  if (typeof problem !== 'object' || problem === null) return undefined;
  const value = (problem as Record<string, unknown>)[name];
  return typeof value === 'string' ? value : undefined;
}

// unwrap returns what a call answered, and throws the problem it described.
export async function unwrap<T>(call: Promise<Answer<T>>): Promise<T> {
  const { data, error, response } = await call;
  if (!response.ok) {
    throw new ApiError(response.status, field(error, 'code') ?? 'unknown', field(error, 'requestId') ?? '', field(error, 'detail'));
  }
  return data as T;
}

// currentAccount is who is signed in, or null when no one is.
export async function currentAccount(): Promise<Account | null> {
  try {
    const account = await unwrap(client.GET('/api/v1/me'));
    csrfToken = account.csrfToken ?? '';
    return account;
  } catch (error) {
    if (error instanceof ApiError && error.status === 401) {
      resetCsrfToken();
      return null;
    }
    throw error;
  }
}

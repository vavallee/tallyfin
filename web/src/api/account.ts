// Signing in and out.
import { useQueryClient } from '@tanstack/react-query';

import { client, resetCsrfToken, unwrap } from './client';

export function useSignIn() {
  const queries = useQueryClient();
  return async (username: string, password: string) => {
    await unwrap(client.POST('/api/v1/auth/sign-in', { body: { username, password } }));
    // Who is signed in, and its CSRF token, are read again.
    await queries.resetQueries({ queryKey: ['me'] });
  };
}

export function useSignOut() {
  const queries = useQueryClient();
  return async () => {
    await unwrap(client.POST('/api/v1/auth/sign-out'));
    resetCsrfToken();
    // Nothing read for one account stays for the next.
    queries.removeQueries({ predicate: (q) => q.queryKey[0] !== 'me' });
    queries.setQueryData(['me'], null);
  };
}

// The recorded plays.
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';

import { client, unwrap } from './client';
import type { components, paths } from './schema.gen';

export type Play = components['schemas']['Play'];
export type PlayDetail = components['schemas']['PlayDetail'];
export type PlaysQuery = NonNullable<paths['/api/v1/plays']['get']['parameters']['query']>;
export type Sort = NonNullable<PlaysQuery['sort']>;

// Dates are days of the reader's own time zone, as they are shown.
export const timeZone = Intl.DateTimeFormat().resolvedOptions().timeZone;

export function usePlays(query: PlaysQuery) {
  return useQuery({
    queryKey: ['plays', query],
    queryFn: () => unwrap(client.GET('/api/v1/plays', { params: { query: { ...query, timeZone } } })),
    placeholderData: keepPreviousData,
  });
}

export function usePlay(id: string) {
  return useQuery({
    queryKey: ['plays', id],
    queryFn: () => unwrap(client.GET('/api/v1/plays/{id}', { params: { path: { id } } })),
  });
}

export function useDelete(done: () => void) {
  const queries = useQueryClient();
  return useMutation({
    mutationFn: (ids: string[]) => unwrap(client.DELETE('/api/v1/plays', { body: { ids } })),
    onSuccess: async () => {
      done();
      await queries.invalidateQueries({ queryKey: ['plays'] });
    },
  });
}

export function useLibraries() {
  return useQuery({
    queryKey: ['libraries'],
    queryFn: async () => {
      const home = await unwrap(client.GET('/api/v1/stats/home', { params: { query: { card: 'libraries' } } }));
      return home.cards.libraries ?? [];
    },
  });
}

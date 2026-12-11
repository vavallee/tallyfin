// The home page: how it is arranged, and the cards on it.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';

import { client, unwrap } from './client';
import { timeZone } from './history';
import type { components } from './schema.gen';

export type Layout = components['schemas']['HomeLayout'];
export type Rank = components['schemas']['Rank'];
export type Peaks = components['schemas']['Peaks'];
export type CardName = Layout['statCards'][number] | 'libraries' | 'recently_added';

// Every statistics card, in the order they are offered.
export const STAT_CARDS: Layout['statCards'] = [
  'top_movies',
  'popular_movies',
  'top_tv',
  'popular_tv',
  'top_music',
  'popular_music',
  'last_watched',
  'top_libraries',
  'top_users',
  'top_platforms',
  'most_concurrent',
];
export const SECTIONS: Layout['sections'] = ['activity', 'statistics', 'libraries', 'recently_added'];

export function useLayout() {
  return useQuery({ queryKey: ['home'], queryFn: () => unwrap(client.GET('/api/v1/home')) });
}

// One card at a time, so that what is hidden is never asked for.
export function useCard<N extends CardName>(card: N, { days, metric, rows }: Layout) {
  return useQuery({
    queryKey: ['stats', card, days, metric, rows],
    queryFn: async () => {
      const query = { card, days, metric, rows, timeZone };
      const home = await unwrap(client.GET('/api/v1/stats/home', { params: { query } }));
      return home.cards[card] ?? null;
    },
  });
}

export function useSaveLayout(done: () => void) {
  const queries = useQueryClient();
  return useMutation({
    mutationFn: (layout: Layout) =>
      unwrap(
        client.PATCH('/api/v1/settings', {
          body: {
            'home.sections': layout.sections.join(','),
            'home.stat_cards': layout.statCards.join(','),
            'home.hidden_libraries': layout.hiddenLibraries.join(','),
            'home.days': layout.days,
            'home.metric': layout.metric,
            'home.rows': layout.rows,
          },
        }),
      ),
    onSuccess: async () => {
      await queries.invalidateQueries({ queryKey: ['home'] });
      done();
    },
  });
}

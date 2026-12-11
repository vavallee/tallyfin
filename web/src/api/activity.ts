// The open plays: read once, then kept up to date by the server's events.
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useState } from 'react';

import { client, unwrap } from './client';
import type { components } from './schema.gen';

export type Activity = components['schemas']['Activity'];

const KEY = ['activity'];

const UPSERTS = ['play.opened', 'play.updated', 'play.stop_requested', 'play.stop_ignored'];

function put(plays: Activity[], play: Activity): Activity[] {
  const at = plays.findIndex((p) => p.id === play.id);
  return at < 0 ? [...plays, play] : plays.map((p, i) => (i === at ? play : p));
}

export function useActivity() {
  const queries = useQueryClient();
  // The plays whose player did not stop when asked.
  const [ignored, setIgnored] = useState<ReadonlySet<string>>(new Set());
  const list = useQuery({
    queryKey: KEY,
    queryFn: async () => (await unwrap(client.GET('/api/v1/activity'))).items,
  });

  useEffect(() => {
    const events = new EventSource('/api/v1/events');
    const again = () => void queries.invalidateQueries({ queryKey: KEY });
    const change = (apply: (plays: Activity[]) => Activity[]) =>
      queries.setQueryData<Activity[]>(KEY, (plays) => plays && apply(plays));
    const play = (e: MessageEvent<string>) => (JSON.parse(e.data) as { play: Activity }).play;

    // What happened before the stream opened, or between two of them, is read.
    events.addEventListener('open', again);
    events.addEventListener('resync', again);
    for (const type of UPSERTS) {
      events.addEventListener(type, (e: MessageEvent<string>) => change((plays) => put(plays, play(e))));
    }
    events.addEventListener('play.stop_ignored', (e: MessageEvent<string>) => {
      const { id } = play(e);
      setIgnored((before) => new Set(before).add(id));
    });
    // A table of history lists the plays still going, too.
    for (const type of ['play.opened', 'play.closed']) {
      events.addEventListener(type, () => void queries.invalidateQueries({ queryKey: ['plays'] }));
    }
    // What has ended counts in the statistics.
    events.addEventListener('play.closed', () => void queries.invalidateQueries({ queryKey: ['stats'] }));
    events.addEventListener('play.closed', (e: MessageEvent<string>) => {
      const { id } = play(e);
      change((plays) => plays.filter((p) => p.id !== id));
      // A read still under way may hold the play that just closed.
      if (queries.isFetching({ queryKey: KEY })) again();
    });
    // The browser reconnects by itself, unless the server refused it: then
    // the session is probably over.
    events.addEventListener('error', () => {
      if (events.readyState === EventSource.CLOSED) void queries.invalidateQueries({ queryKey: ['me'] });
    });
    return () => events.close();
  }, [queries]);

  return { list, ignored };
}

export type Live = ReturnType<typeof useActivity>;

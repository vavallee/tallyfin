import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http as raw } from 'msw';
import { describe, expect, it } from 'vitest';

import { App } from '../app/App';
import { FakeEventSource } from '../test/events';
import { activityIs, layoutIs, server, signedIn, signedInAs, type Layout } from '../test/server';

const API = 'http://tallyfin.test/api/v1';

const rank = { id: 'a', name: 'Arrival', plays: 3, durationMs: 5_400_000, users: 2, serverId: 1 };
const peak = (count: number) => ({ count, at: count ? '2026-01-02T20:00:00Z' : null });

const cards: Record<string, unknown> = {
  top_movies: [rank],
  popular_movies: [rank],
  top_tv: [{ ...rank, name: 'Severance', plays: 1 }],
  popular_tv: [],
  top_music: [{ ...rank, name: 'Low' }],
  popular_music: [{ ...rank, name: 'Low' }],
  top_libraries: [{ ...rank, name: 'Films' }],
  top_users: [{ ...rank, name: 'Ada' }],
  top_platforms: [{ ...rank, name: 'Jellyfin Web' }],
  last_watched: [{ serverId: 1, itemId: 'a', name: 'Pilot', series: 'Severance', user: 'Ada', at: '2026-01-02T10:00:00Z' }],
  most_concurrent: { all: peak(4), directPlay: peak(2), copy: peak(0), transcode: peak(3) },
  libraries: [
    { id: 3, serverId: 1, name: 'Films', counts: { Movie: 12 } },
    { id: 4, serverId: 1, name: 'Shows', counts: { Series: 2, Season: 5, Episode: 40 } },
  ],
  recently_added: [
    { serverId: 1, itemId: 'n1', name: '<img src=x onerror=alert(1)>', kind: 'Movie', library: 'Films', at: '2026-01-03T00:00:00Z' },
  ],
};

const asked: URLSearchParams[] = [];

const statistics = raw.get(`${API}/stats/home`, ({ request }) => {
  const query = new URL(request.url).searchParams;
  asked.push(query);
  const card = query.get('card') ?? '';
  return HttpResponse.json({ after: '2026-01-01', before: '2026-01-30', cards: { [card]: cards[card] } });
});

const wanted = () => asked.map((q) => q.get('card')).sort();

const ALL: Partial<Layout> = {
  sections: ['activity', 'statistics', 'libraries', 'recently_added'],
  statCards: [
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
  ],
};

function showing(layout: Partial<Layout>, role = signedIn()) {
  asked.length = 0;
  server.use(role, activityIs(), layoutIs(layout), statistics);
  window.history.pushState({}, '', '/');
  render(<App />);
}

const card = (name: string) => screen.findByRole('region', { name });

describe('the cards of the home page', () => {
  it.each([
    ['Most watched films', 'Arrival', '3 plays'],
    ['Most popular films', 'Arrival', '2 users'],
    ['Most watched series', 'Severance', '1 play'],
    ['Most watched artists', 'Low', '3 plays'],
    ['Most popular artists', 'Low', '2 users'],
    ['Most active libraries', 'Films', '3 plays'],
    ['Most active users', 'Ada', '3 plays'],
    ['Most used clients', 'Jellyfin Web', '3 plays'],
  ])('%s', async (title, name, value) => {
    showing(ALL);

    const region = await card(title);

    expect(await within(region).findByText(name)).toBeInTheDocument();
    expect(region).toHaveTextContent(value);
  });

  it('shows what was last watched, by whom', async () => {
    showing(ALL);

    const region = await card('Last watched');

    expect(await within(region).findByText('Severance · Pilot')).toBeInTheDocument();
    expect(region).toHaveTextContent('Ada · Jan 2, 2026');
  });

  it('shows the most streams at once, overall and by decision', async () => {
    showing(ALL);

    const region = await card('Most streams at once');

    await waitFor(() => expect(region).toHaveTextContent('All4'));
    expect(region).toHaveTextContent('Direct play2');
    expect(region).toHaveTextContent('Copy0');
    expect(region).toHaveTextContent('Transcode3');
  });

  it('says when a card is empty', async () => {
    showing(ALL);

    const region = await card('Most popular series');

    expect(await within(region).findByText('Nothing in this period.')).toBeInTheDocument();
  });

  it('asks for the period, the measure and the rows of the layout, and shows durations', async () => {
    showing({ sections: ['statistics'], statCards: ['top_movies'], days: 7, metric: 'duration', rows: 5 });

    expect(await within(await card('Most watched films')).findByText('1:30:00')).toBeInTheDocument();
    expect(Object.fromEntries(asked[0] ?? [])).toMatchObject({
      card: 'top_movies',
      days: '7',
      metric: 'duration',
      rows: '5',
      timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    });
    expect(screen.getByRole('heading', { name: 'Watch statistics, last 7 days' })).toBeInTheDocument();
  });

  it('counts what each library holds, but for those hidden', async () => {
    showing({ sections: ['libraries'], hiddenLibraries: [3] });

    const region = await card('Shows');

    expect(region).toHaveTextContent('Series2');
    expect(region).toHaveTextContent('Episodes40');
    expect(screen.queryByRole('region', { name: 'Films' })).not.toBeInTheDocument();
  });

  it('shows what was added, with its picture and the name as text', async () => {
    showing({ sections: ['recently_added'] });

    const region = await card('Recently added');

    expect(await within(region).findByText('<img src=x onerror=alert(1)>')).toBeInTheDocument();
    expect(region.querySelectorAll('img')).toHaveLength(1);
    expect(region.querySelector('img')).toHaveAttribute('src', '/api/v1/images/1/n1/Primary?maxWidth=200');
  });
});

describe('the layout of the home page', () => {
  it('says when there is no library, and nothing added', async () => {
    server.use(raw.get(`${API}/stats/home`, () => HttpResponse.json({ cards: { libraries: [], recently_added: [] } })));
    asked.length = 0;
    server.use(signedIn(), activityIs(), layoutIs({ sections: ['libraries', 'recently_added'] }));
    window.history.pushState({}, '', '/');
    render(<App />);

    expect(await screen.findByText('No libraries yet.')).toBeInTheDocument();
    expect(await screen.findByText('Nothing has been added.')).toBeInTheDocument();
  });

  it('asks the API nothing for what is hidden', async () => {
    showing({ sections: ['statistics'], statCards: ['top_users'] });

    await within(await card('Most active users')).findByText('Ada');

    expect(wanted()).toEqual(['top_users']);
    expect(screen.queryByRole('heading', { name: 'Activity' })).not.toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'Recently added' })).not.toBeInTheDocument();
  });

  it('puts the sections in its order', async () => {
    showing({ sections: ['recently_added', 'activity'] });

    await screen.findByRole('heading', { name: 'Activity' });

    expect(screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)).toEqual(['Recently added', 'Activity']);
  });

  it('follows what ends', async () => {
    showing({ sections: ['statistics'], statCards: ['top_users'] });
    await within(await card('Most active users')).findByText('Ada');

    FakeEventSource.latest().emit('play.closed', { type: 'play.closed', play: { id: 'x' } });

    await waitFor(() => expect(wanted()).toEqual(['top_users', 'top_users']));
  });

  it('is changed by an administrator', async () => {
    const patches: unknown[] = [];
    server.use(
      raw.patch(`${API}/settings`, async ({ request }) => {
        patches.push(await request.json());
        return HttpResponse.json({ items: [] });
      }),
    );
    showing({ sections: ['activity', 'libraries'], statCards: ['top_users'] });
    await card('Films');

    await userEvent.click(screen.getByRole('button', { name: 'Customise' }));
    const dialog = screen.getByRole('dialog', { name: 'Customise the home page' });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Move Libraries up' }));
    await userEvent.click(within(dialog).getByRole('checkbox', { name: 'Watch statistics' }));
    await userEvent.click(within(dialog).getByRole('checkbox', { name: 'Most watched films' }));
    await userEvent.click(await within(dialog).findByRole('checkbox', { name: 'Shows' }));
    await userEvent.clear(within(dialog).getByLabelText('Days of statistics'));
    await userEvent.type(within(dialog).getByLabelText('Days of statistics'), '14');
    await userEvent.selectOptions(within(dialog).getByLabelText('Rank by'), 'duration');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(patches).toEqual([
      {
        'home.sections': 'libraries,activity,statistics',
        'home.stat_cards': 'top_movies,top_users',
        'home.hidden_libraries': '4',
        'home.days': 14,
        'home.metric': 'duration',
        'home.rows': 10,
      },
    ]);
  });

  it('is not offered for change to others', async () => {
    showing({}, signedInAs('viewer'));

    await screen.findByRole('heading', { name: 'Activity' });

    expect(screen.queryByRole('button', { name: 'Customise' })).not.toBeInTheDocument();
  });
});

import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http as raw } from 'msw';
import { describe, expect, it } from 'vitest';

import { App } from '../app/App';
import { activityIs, server, signedIn, signedInAs, type Play, type PlayDetail } from '../test/server';

const API = 'http://tallyfin.test/api/v1';

const pilot: Play = {
  id: 'p1',
  groupId: 'p1',
  groupCount: 1,
  playIds: ['p1'],
  serverId: 1,
  userId: 7,
  user: 'ada',
  friendlyName: 'Ada L',
  userArchived: false,
  itemId: 'a1',
  title: 'Pilot',
  item: { seriesName: 'A series', parentIndex: 2, index: 1 },
  mediaType: 'episode',
  client: 'Jellyfin Web',
  deviceName: 'Firefox',
  deviceType: 'Browser',
  address: '203.0.113.9',
  startedAt: '2026-01-02T10:00:00Z',
  stoppedAt: '2026-01-02T10:50:00Z',
  playMs: 2_400_000,
  pausedMs: 600_000,
  percent: 60,
  watched: false,
  counted: true,
  open: false,
  decision: 'transcode',
};

const film: Play = {
  ...pilot,
  id: 'f2',
  groupId: 'f1',
  groupCount: 2,
  playIds: ['f1', 'f2'],
  title: 'The Film',
  item: {},
  mediaType: 'movie',
  watched: true,
  percent: 97,
  decision: 'direct_play',
};

const asked: URL[] = [];

function history(...items: Play[]) {
  return raw.get(`${API}/plays`, ({ request }) => {
    const url = new URL(request.url);
    asked.push(url);
    const group = url.searchParams.get('groupId');
    const rows = group ? [{ ...film, id: 'f1', groupCount: 1, playIds: ['f1'], title: 'The Film, first part' }] : items;
    return HttpResponse.json({
      items: rows,
      total: 40,
      filtered: items.length,
      durationMs: 36_000_000,
      filteredDurationMs: 4_800_000,
    });
  });
}

const libraries = raw.get(`${API}/stats/home`, () =>
  HttpResponse.json({
    after: '2026-01-01',
    before: '2026-01-31',
    cards: { libraries: [{ id: 3, serverId: 1, name: 'Films', counts: {} }] },
  }),
);

async function showing(items: Play[], role = signedIn(), path = '/history') {
  asked.length = 0;
  server.use(role, activityIs(), history(...items), libraries);
  window.history.pushState({}, '', path);
  render(<App />);
  return screen.findByRole('table', { name: 'History' });
}

// The text under a column heading in the row that holds a title.
function cell(table: HTMLElement, title: string, column: string): HTMLElement {
  const headings = within(table).getAllByRole('columnheader').map((h) => h.textContent);
  const row = within(table).getByText(title, { exact: false }).closest('tr');
  const found = row?.querySelectorAll<HTMLElement>('td')[headings.indexOf(column)];
  if (!found) throw new Error(`no ${column} in the row of ${title}`);
  return found;
}

const last = () => asked[asked.length - 1]?.searchParams;

describe('a row of the history', () => {
  it.each([
    ['Date', 'Jan 2, 2026'],
    ['User', 'Ada L'],
    ['IP address', '203.0.113.9'],
    ['Product', 'Jellyfin Web'],
    ['Platform', 'Browser'],
    ['Player', 'Firefox'],
    ['Title', 'A series · S2 · E1 · Pilot'],
    ['Streamed', 'Transcode'],
    ['Paused', '10:00'],
    ['Duration', '40:00'],
  ])('has %s', async (column, text) => {
    const table = await showing([pilot]);

    expect(cell(table, 'Pilot', column)).toHaveTextContent(text);
  });

  it('has when it started and stopped, as times of day', async () => {
    const table = await showing([pilot]);

    expect(cell(table, 'Pilot', 'Started').textContent).toMatch(/^\d\d:\d\d [AP]M$/);
    expect(cell(table, 'Pilot', 'Stopped').textContent).toMatch(/^\d\d:\d\d [AP]M$/);
  });

  it.each([
    [{ percent: 0 }, 'Watched 0%'],
    [{ percent: 30 }, 'Watched 25%'],
    [{ percent: 60 }, 'Watched 50%'],
    [{ percent: 89 }, 'Watched 75%'],
    [{ percent: 97, watched: true }, 'Watched'],
    [{ percent: null }, 'Progress not reported'],
  ])('shows how much was watched in quarters: %o', async (play, name) => {
    const table = await showing([{ ...pilot, ...play }]);

    expect(within(table).getByRole('img', { name })).toBeInTheDocument();
  });

  it('says a play is still going, and cannot stop what has not stopped', async () => {
    const table = await showing([{ ...pilot, open: true, stoppedAt: null }]);

    expect(cell(table, 'Pilot', 'Stopped')).toHaveTextContent('Playing now');
  });

  it('shows a hostile title and device name as text', async () => {
    const hostile = '<img src=x onerror="alert(1)"><script>alert(2)</script>';

    const table = await showing([{ ...pilot, title: hostile, item: {}, deviceName: hostile }]);

    expect(within(table).getAllByText(hostile)).toHaveLength(2);
    expect(table.querySelector('script')).toBeNull();
    expect(table.querySelectorAll('img[src="x"]')).toHaveLength(0);
  });

  it('has no addresses for a user, and no way to delete', async () => {
    const table = await showing([{ ...pilot, address: undefined }], signedInAs('user'));

    expect(within(table).queryByRole('columnheader', { name: 'IP address' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument();
  });
});

describe('the history page', () => {
  it('totals what is shown and all there is', async () => {
    await showing([pilot]);

    expect(screen.getByText('1 of 40 rows · 1:20:00 of 10:00:00 played')).toBeInTheDocument();
  });

  it('filters by what is entered, and keeps it in the address', async () => {
    await showing([pilot]);

    await userEvent.type(screen.getByLabelText('User name'), 'ada');
    await userEvent.selectOptions(screen.getByLabelText('Media type'), 'movie');
    await userEvent.selectOptions(screen.getByLabelText('Streaming'), 'transcode');
    await userEvent.selectOptions(await screen.findByLabelText('Library'), '3');
    await userEvent.type(screen.getByLabelText('From'), '2026-01-01');
    await userEvent.type(screen.getByLabelText('To'), '2026-01-31');
    await userEvent.type(screen.getByLabelText('Search'), 'pil');
    await userEvent.click(screen.getByRole('button', { name: 'Apply filters' }));

    await waitFor(() => expect(last()?.get('user')).toBe('ada'));
    expect(Object.fromEntries(last() ?? [])).toMatchObject({
      mediaType: 'movie',
      decision: 'transcode',
      libraryId: '3',
      after: '2026-01-01',
      before: '2026-01-31',
      search: 'pil',
      timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    });
    expect(window.location.search).toContain('user=ada');
  });

  it('takes the filters of its address, the parents of items among them', async () => {
    await showing([pilot], signedIn(), '/history?grandparentId=s1&parentId=n1&itemId=a1&user=ada&nonsense=1');

    expect(Object.fromEntries(last() ?? [])).toMatchObject({ grandparentId: 's1', parentId: 'n1', itemId: 'a1', user: 'ada' });
    expect(last()?.has('nonsense')).toBe(false);
    expect(screen.getByLabelText('User name')).toHaveValue('ada');
  });

  it('sorts by a column, and the other way when asked again', async () => {
    const table = await showing([pilot]);

    await userEvent.click(within(table).getByRole('button', { name: 'Duration' }));
    await waitFor(() => expect(last()?.get('sort')).toBe('duration'));
    expect(last()?.get('order')).toBe('desc');
    await userEvent.click(within(table).getByRole('button', { name: 'Duration' }));
    await waitFor(() => expect(last()?.get('order')).toBe('asc'));
  });

  it('pages through the rows', async () => {
    server.use(
      signedIn(),
      activityIs(),
      libraries,
      raw.get(`${API}/plays`, ({ request }) => {
        asked.push(new URL(request.url));
        return HttpResponse.json({ items: [pilot], total: 40, filtered: 40, durationMs: 0, filteredDurationMs: 0 });
      }),
    );
    asked.length = 0;
    window.history.pushState({}, '', '/history');
    render(<App />);

    expect(await screen.findByRole('button', { name: 'Previous' })).toBeDisabled();
    await userEvent.click(screen.getByRole('button', { name: 'Next' }));
    await waitFor(() => expect(last()?.get('offset')).toBe('25'));
    expect(screen.getByRole('button', { name: 'Next' })).toBeDisabled();
  });

  it('opens a group to its parts', async () => {
    const table = await showing([film]);

    await userEvent.click(within(table).getByRole('button', { name: 'Show the 2 parts' }));

    expect(await within(table).findByText('The Film, first part')).toBeInTheDocument();
    expect(Object.fromEntries(last() ?? [])).toMatchObject({ groupId: 'f1', grouping: 'false', includeArchived: 'true' });
    await userEvent.click(within(table).getByRole('button', { name: 'Hide the parts' }));
    expect(within(table).queryByText('The Film, first part')).not.toBeInTheDocument();
  });

  it('deletes the rows selected in edit mode, every part of a group', async () => {
    const deleted: unknown[] = [];
    server.use(
      raw.delete(`${API}/plays`, async ({ request }) => {
        deleted.push(await request.json());
        return HttpResponse.json({ deleted: 2 });
      }),
    );
    const table = await showing([film, { ...pilot, open: true, stoppedAt: null }]);

    await userEvent.click(screen.getByRole('button', { name: 'Edit' }));
    expect(within(table).getAllByRole('checkbox')).toHaveLength(1); // an open play cannot be deleted
    await userEvent.click(within(table).getByRole('checkbox', { name: 'Select The Film' }));
    await userEvent.click(screen.getByRole('button', { name: 'Delete 1 row' }));
    const dialog = screen.getByRole('dialog', { name: 'Delete history' });
    expect(deleted).toEqual([]);
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));

    await waitFor(() => expect(deleted).toEqual([{ ids: ['f1', 'f2'] }]));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  });

  it('says when it cannot read the history', async () => {
    server.use(
      signedIn(),
      activityIs(),
      libraries,
      raw.get(`${API}/plays`, () => HttpResponse.json({ code: 'internal', requestId: 'r9' }, { status: 500 })),
    );
    window.history.pushState({}, '', '/history');
    render(<App />);

    expect(await screen.findByRole('alert')).toHaveTextContent('r9');
  });
});

describe('the stream information of a recorded play', () => {
  const detail: PlayDetail = {
    ...pilot,
    unobservedMs: 0,
    pauseCount: 1,
    startPositionTicks: 0,
    finalPositionTicks: null,
    runtimeTicks: null,
    streams: [
      {
        kind: 'video',
        segment: 1,
        from: '2026-01-02T10:00:00Z',
        to: '2026-01-02T10:20:00Z',
        source: { codec: 'hevc', height: 2160 },
        delivered: { codec: 'hevc', height: 2160, playMethod: 'DirectPlay' },
        decision: 'direct_play',
        transcodeReasons: [],
      },
      {
        kind: 'video',
        segment: 2,
        from: '2026-01-02T10:20:00Z',
        to: null,
        source: { codec: 'hevc', height: 2160 },
        delivered: { codec: '<b>h264</b>', height: 720, playMethod: 'Transcode' },
        decision: 'transcode',
        transcodeReasons: ['VideoCodecNotSupported'],
        hardware: 'vaapi',
      },
    ],
    changes: [],
    participants: ['Grace'],
  };

  it('shows every segment, source against what was streamed', async () => {
    server.use(raw.get(`${API}/plays/p1`, () => HttpResponse.json(detail)));
    const table = await showing([pilot]);

    await userEvent.click(within(table).getByRole('button', { name: /Stream information/ }));
    const dialog = await screen.findByRole('dialog', { name: 'Stream information' });

    const segments = await within(dialog).findAllByRole('table');
    expect(segments).toHaveLength(2);
    expect(segments[0]).toHaveTextContent('Direct play');
    expect(segments[1]).toHaveTextContent('hevc · 2160p');
    expect(segments[1]).toHaveTextContent('<b>h264</b> · 720p');
    expect(dialog).toHaveTextContent('VideoCodecNotSupported');
    expect(dialog).toHaveTextContent('vaapi');
    expect(dialog).toHaveTextContent('Also watching: Grace');
    expect(dialog.querySelector('b')).toBeNull();
  });
});

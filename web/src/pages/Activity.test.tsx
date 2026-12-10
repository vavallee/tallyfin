import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http as raw } from 'msw';
import { describe, expect, it } from 'vitest';

import { App } from '../app/App';
import { FakeEventSource } from '../test/events';
import { bare, channel, full, recorded } from '../test/plays';
import { activityIs, server, signedIn, signedInAs, type Activity } from '../test/server';

async function showing(...plays: Activity[]) {
  server.use(signedIn(), activityIs(...plays));
  window.history.pushState({}, '', '/');
  render(<App />);
  return screen.findAllByRole('article');
}

// The value shown against a label of a card.
function row(card: HTMLElement, label: string): string {
  const term = within(card).getByText(label, { selector: 'dt' });
  return term.nextElementSibling?.textContent ?? '';
}

async function one(play: Activity): Promise<HTMLElement> {
  const [card] = await showing(play);
  if (!card) throw new Error('no card');
  return card;
}

describe('a card of a play', () => {
  it('names what is played and who plays it', async () => {
    const card = await one(full);

    expect(within(card).getByRole('heading')).toHaveTextContent('A series');
    expect(card).toHaveTextContent('S2 · E0 · Pilot');
    expect(card).toHaveTextContent('2024');
    expect(card).toHaveTextContent('Episode');
    expect(card).toHaveTextContent('Playing');
    expect(card).toHaveTextContent('Ada');
    expect(within(card).getByText('Archived')).toBeInTheDocument();
    expect(card.querySelector('img.art')).toHaveAttribute('src', `/api/v1/images/1/${full.itemId}/Primary?maxWidth=200`);
  });

  it('shows the player and where it is', async () => {
    const card = await one(full);

    expect(row(card, 'Player')).toBe('Jellyfin Web 10.11.0 · Firefox');
    expect(within(card).getByRole('img', { name: 'Web browser' })).toBeInTheDocument();
    expect(row(card, 'Location')).toBe('WAN · 203.0.113.9');
  });

  it('shows how it is streamed, saying what is derived or estimated', async () => {
    const card = await one(full);

    expect(row(card, 'Stream')).toBe('Transcode · 1.5× speed (derived)');
    expect(row(card, 'Container')).toBe('Converting mkv to ts');
    expect(row(card, 'Bitrate')).toBe('4.0 Mbps (estimated, from the transcode)');
    expect(row(card, 'Video')).toBe('Transcode · hevc 2160p HDR10 → h264 720p · server HW setting: vaapi');
    expect(row(card, 'Audio')).toBe('Copy · eng eac3 5.1 Atmos → eac3 6 ch');
    expect(row(card, 'Subtitle')).toBe('Burned in · fre pgssub (derived)');
    expect(within(card).getByText('(estimated, from the transcode)')).toHaveAttribute('title');
    expect(within(card).getByRole('progressbar', { name: 'Transcoded' })).toHaveAttribute('value', '42');
  });

  it('shows how far it has got and when it ends', async () => {
    const card = await one(full);

    expect(card).toHaveTextContent('1:30 / 1:00:00');
    expect(card).toHaveTextContent('Ends at');
    expect(within(card).getByRole('progressbar', { name: 'Progress' })).toHaveAttribute('value', '90');
  });

  it('shows the channel and programme of live TV', async () => {
    const card = await one(channel);

    expect(row(card, 'Channel')).toBe('7 · News');
    expect(row(card, 'Programme')).toContain('Evening');
    expect(row(card, 'Container')).toBe('Not reported by Jellyfin');
  });

  it('says what Jellyfin did not report, and never shows a zero for it', async () => {
    const card = await one(bare);

    for (const label of ['Player', 'Location', 'Stream', 'Container', 'Bitrate', 'Video', 'Audio', 'Subtitle']) {
      expect(row(card, label)).toBe('Not reported by Jellyfin');
    }
    expect(card).not.toHaveTextContent(/\b0(\.0)? (Mbps|ch)\b|\b0p\b/);
    expect(within(card).queryByRole('progressbar')).not.toBeInTheDocument();
  });

  it('shows a hostile device name and title as text', async () => {
    const hostile = '<img src=x onerror="alert(1)"><script>alert(2)</script>';

    const card = await one({ ...bare, title: hostile, deviceName: hostile, client: 'x' });

    expect(within(card).getByRole('heading')).toHaveTextContent(hostile);
    expect(row(card, 'Player')).toBe(`x · ${hostile}`);
    expect(card.querySelector('script')).toBeNull();
    expect(card.querySelectorAll('img[src="x"]')).toHaveLength(0);
  });

  it('renders every recorded play', async () => {
    const cards = await showing(...recorded);

    expect(cards).toHaveLength(recorded.length);
    for (const card of cards) expect(card).not.toHaveTextContent(/undefined|null|NaN/);
  });
});

describe('the activity page', () => {
  it('counts the streams in its header and in the title of the tab', async () => {
    await showing(full, { ...channel, network: 'lan' });

    const header = screen.getByRole('region', { name: 'Totals' });
    expect(row(header, 'Streams')).toBe('2');
    expect(row(header, 'Direct play')).toBe('1');
    expect(row(header, 'Direct stream')).toBe('0');
    expect(row(header, 'Transcode')).toBe('1');
    expect(row(header, 'Bandwidth (estimated)')).toBe('4.0 Mbps · WAN 4.0 Mbps · LAN not reported · 1 not reported');
    await waitFor(() => expect(document.title).toBe('(2) Tallyfin'));
  });

  it('says only once that no bitrate was reported', async () => {
    await showing({ ...bare, network: 'lan' });

    const header = screen.getByRole('region', { name: 'Totals' });
    expect(row(header, 'Bandwidth (estimated)')).toBe('Not reported by Jellyfin');
  });

  it('says that nothing is playing', async () => {
    server.use(signedIn(), activityIs());
    window.history.pushState({}, '', '/');
    render(<App />);

    expect(await screen.findByText('Nothing is playing.')).toBeInTheDocument();
    expect(document.title).toBe('Tallyfin');
  });

  it('follows the events of the server without asking again', async () => {
    await showing(full);
    const events = FakeEventSource.latest();
    expect(events.url).toBe('/api/v1/events');

    act(() => events.emit('play.opened', { type: 'play.opened', play: channel }));
    await waitFor(() => expect(screen.getAllByRole('article')).toHaveLength(2));

    act(() => events.emit('play.updated', { type: 'play.updated', play: { ...full, state: 'paused' } }));
    expect(await screen.findByText('Paused')).toBeInTheDocument();

    act(() => events.emit('play.closed', { type: 'play.closed', play: full }));
    await waitFor(() => expect(screen.getAllByRole('article')).toHaveLength(1));
  });

  it('reads the list again when told to resync', async () => {
    await showing(full);

    server.use(activityIs(channel));
    act(() => FakeEventSource.latest().emit('resync'));

    expect(await screen.findByRole('heading', { name: 'News' })).toBeInTheDocument();
  });

  it('shows the sign-in page when the stream ends for good with the session', async () => {
    await showing(full);

    server.use(
      raw.get('http://tallyfin.test/api/v1/me', () => HttpResponse.json({ code: 'authentication_required' }, { status: 401 })),
    );
    const events = FakeEventSource.latest();
    events.close();
    act(() => events.emit('error'));

    expect(await screen.findByRole('heading', { name: 'Sign in' })).toBeInTheDocument();
  });
});

describe('what an administrator can do with a play', () => {
  it('asks the client to stop, with a message, and says it was only requested', async () => {
    const asked: unknown[] = [];
    server.use(
      raw.post('http://tallyfin.test/api/v1/activity/full/stop', async ({ request }) => {
        asked.push(await request.json());
        return HttpResponse.json({ status: 'stop_requested' }, { status: 202 });
      }),
    );
    const card = await one(full);

    await userEvent.click(within(card).getByRole('button', { name: 'Stop' }));
    const dialog = screen.getByRole('dialog', { name: 'Stop this stream' });
    await userEvent.type(within(dialog).getByLabelText('Message to the viewer (optional)'), 'Bedtime');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Request stop' }));

    expect(await within(dialog).findByText(/Stop requested/)).toBeInTheDocument();
    expect(asked).toEqual([{ message: 'Bedtime' }]);
    await userEvent.click(within(dialog).getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(card).toHaveTextContent('Stop requested');
  });

  it('says when the client did not stop', async () => {
    await showing(full);

    act(() =>
      FakeEventSource.latest().emit('play.stop_ignored', {
        type: 'play.stop_ignored',
        play: { ...full, stopRequestedAt: '2026-01-01T10:01:00Z' },
      }),
    );

    expect(await screen.findByText('The client did not stop.')).toBeInTheDocument();
  });

  it('says why a stop could not be requested', async () => {
    server.use(
      raw.post('http://tallyfin.test/api/v1/activity/full/stop', () =>
        HttpResponse.json({ code: 'upstream_unreachable', detail: 'The server could not be asked.' }, { status: 502 }),
      ),
    );
    const card = await one(full);

    await userEvent.click(within(card).getByRole('button', { name: 'Stop' }));
    await userEvent.click(screen.getByRole('button', { name: 'Request stop' }));

    expect(await screen.findByRole('alert')).toHaveTextContent('The server could not be asked.');
  });

  it('shows the stream information as text', async () => {
    server.use(
      raw.get('http://tallyfin.test/api/v1/activity/full/stream-info', () =>
        HttpResponse.json({ source: 'ws', receivedAt: '2026-01-01T10:00:05Z', session: { Client: '<b>x</b>' } }),
      ),
    );
    const card = await one(full);

    await userEvent.click(within(card).getByRole('button', { name: 'Stream information' }));

    const dialog = await screen.findByRole('dialog', { name: 'Stream information' });
    expect(await within(dialog).findByText(/"Client": "<b>x<\/b>"/)).toBeInTheDocument();
    expect(dialog.querySelector('b')).toBeNull();
  });

  it.each(['viewer', 'user'] as const)('is not offered to a %s', async (role) => {
    server.use(signedInAs(role), activityIs(full));
    window.history.pushState({}, '', '/');
    render(<App />);
    const card = await screen.findByRole('article');

    expect(within(card).queryByRole('button')).not.toBeInTheDocument();
  });
});

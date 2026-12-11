// The columns of a table of recorded plays.
import type { ReactNode } from 'react';

import type { Play, Sort } from '../api/history';
import { known, t, type Key } from '../i18n';
import { clock, day, duration } from './format';
import { Platform } from './Platform';
import { Watched } from './Watched';

export interface Column {
  label: Key;
  sort?: Sort;
  // Left out for a role that is sent nothing to put there.
  address?: boolean;
  cell: (play: Play, show: (play: Play) => void) => ReactNode;
}

const unreported = () => <span className="muted">{t('value.notReported')}</span>;

const time = (at: string) => clock(new Date(at));

// The series or album artist before the item's own name.
export function name(play: Play): string {
  const item = play.item as { seriesName?: string; parentIndex?: number; index?: number; albumArtist?: string };
  const numbers = [
    item.parentIndex !== undefined && `S${item.parentIndex}`,
    item.index !== undefined && `E${item.index}`,
  ];
  const parts = item.seriesName ? [item.seriesName, ...numbers, play.title] : [item.albumArtist, play.title];
  return parts.filter(Boolean).join(' · ');
}

export const COLUMNS: Column[] = [
  { label: 'history.date', sort: 'date', cell: (p) => day(new Date(p.startedAt)) },
  { label: 'history.user', sort: 'user', cell: (p) => p.friendlyName ?? p.user },
  { label: 'history.address', sort: 'ip', address: true, cell: (p) => p.address ?? unreported() },
  { label: 'history.product', sort: 'product', cell: (p) => p.client ?? unreported() },
  {
    label: 'history.platform',
    sort: 'platform',
    cell: (p) => (
      <>
        <Platform client={p.client ?? ''} /> {p.deviceType}
      </>
    ),
  },
  { label: 'history.player', sort: 'player', cell: (p) => p.deviceName ?? unreported() },
  { label: 'history.name', sort: 'title', cell: (p) => name(p) },
  {
    label: 'history.streamed',
    cell: (p, show) => (
      <button type="button" className="link" onClick={() => show(p)}>
        {known(`decision.${p.decision}`, p.decision)}
        <span className="visually-hidden"> {t('info.button')}</span>
      </button>
    ),
  },
  { label: 'history.started', sort: 'started', cell: (p) => time(p.startedAt) },
  { label: 'history.paused', sort: 'paused', cell: (p) => duration(p.pausedMs / 1000) },
  {
    label: 'history.stopped',
    sort: 'stopped',
    cell: (p) => (p.stoppedAt ? time(p.stoppedAt) : <span className="badge">{t('history.playing')}</span>),
  },
  { label: 'history.duration', sort: 'duration', cell: (p) => duration(p.playMs / 1000) },
  { label: 'history.watched', cell: (p) => <Watched play={p} /> },
];

import { useState, type ReactNode } from 'react';

import type { Activity } from '../api/activity';
import { known, t, type Key } from '../i18n';
import * as describe from './describe';
import { clock, duration } from './format';
import { Platform } from './Platform';
import { StopDialog } from './StopDialog';
import { StreamInfoDialog } from './StreamInfoDialog';

const ROWS: [Key, (play: Activity) => ReactNode][] = [
  ['card.stream', describe.stream],
  ['card.container', describe.container],
  ['card.bitrate', describe.bits],
  ['card.video', describe.video],
  ['card.audio', describe.audio],
  ['card.subtitle', describe.subtitle],
  ['card.player', describe.player],
  ['card.location', describe.location],
];

const LIVE_ROWS: [Key, (play: Activity) => ReactNode][] = [
  ['card.channel', (p) => [p.liveChannel?.number, p.liveChannel?.channel].filter(Boolean).join(' · ') || null],
  ['card.programme', describe.programme],
];

// The heading is the series where there is one, with the item under it.
function Names({ play }: { play: Activity }) {
  const { seriesName, parentIndex, index, productionYear, type, albumArtist, album } = play.snapshot ?? {};
  const numbers = [parentIndex !== undefined && `S${parentIndex}`, index !== undefined && `E${index}`];
  const episode = seriesName ? [...numbers, play.title] : [albumArtist, album];
  const about = [type && known(`type.${type}`, type), productionYear];
  return (
    <>
      <h2>{seriesName ?? play.title ?? t('value.notReported')}</h2>
      <p>{episode.filter(Boolean).join(' · ')}</p>
      <p className="muted">{about.filter(Boolean).join(' · ')}</p>
    </>
  );
}

// asOf is when the position was read, in milliseconds.
function Progress({ play, asOf }: { play: Activity; asOf: number }) {
  const total = play.runtimeSeconds;
  const at = duration(play.positionSeconds);
  if (!total) return <p>{at}</p>;
  const left = Math.max(total - play.positionSeconds, 0);
  return (
    <div className="progress">
      <progress aria-label={t('card.progress')} value={play.positionSeconds} max={total} />
      <span>{`${at} / ${duration(total)}`}</span>
      {play.state === 'playing' && (
        <span className="muted">{t('card.endsAt', { time: clock(new Date(asOf + left * 1000)) })}</span>
      )}
    </div>
  );
}

function Controls({ play }: { play: Activity }) {
  const [open, setOpen] = useState<'stop' | 'info'>();
  const [asked, setAsked] = useState(false);
  const close = () => setOpen(undefined);
  return (
    <div className="controls">
      <button type="button" onClick={() => setOpen('stop')}>
        {t('stop.button')}
      </button>
      <button type="button" onClick={() => setOpen('info')}>
        {t('info.button')}
      </button>
      {(asked || play.stopRequestedAt) && <span className="muted">{t('stop.requested')}</span>}
      {open === 'stop' && <StopDialog play={play.id} close={close} requested={() => setAsked(true)} />}
      {open === 'info' && <StreamInfoDialog play={play.id} close={close} />}
    </div>
  );
}

function Artwork({ play }: { play: Activity }) {
  const [missing, setMissing] = useState(false);
  if (missing) return null;
  const src = `/api/v1/images/${play.serverId}/${encodeURIComponent(play.itemId)}/Primary?maxWidth=200`;
  return <img className="art" src={src} alt="" onError={() => setMissing(true)} />;
}

interface Props {
  play: Activity;
  asOf: number;
  admin: boolean;
  ignored: boolean;
}

export function PlayCard({ play, asOf, admin, ignored }: Props) {
  const rows = play.liveChannel ? [...LIVE_ROWS, ...ROWS] : ROWS;
  const progress = play.stream.transcodeProgress;
  return (
    <article className="card">
      <Artwork play={play} />
      <div className="card-body">
        <Names play={play} />
        <p className="who">
          <Platform client={play.client ?? ''} />
          <span>{play.userName ?? t('value.notReported')}</span>
          {play.userArchived && <span className="badge">{t('card.archived')}</span>}
          <span className="muted">{t(`card.${play.state}`)}</span>
        </p>
        <Progress play={play} asOf={asOf} />
        <dl>
          {rows.map(([label, value]) => (
            <div key={label}>
              <dt>{t(label)}</dt>
              <dd>{value(play) ?? <span className="muted">{t('value.notReported')}</span>}</dd>
            </div>
          ))}
        </dl>
        {progress !== undefined && <progress aria-label={t('card.transcoded')} value={progress} max={100} />}
        {ignored && <p role="status">{t('stop.ignored')}</p>}
        {admin && <Controls play={play} />}
      </div>
    </article>
  );
}

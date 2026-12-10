// What a card says about a stream. null means Jellyfin did not report it.
import type { ReactNode } from 'react';

import type { Activity } from '../api/activity';
import { t, type Key, known } from '../i18n';
import { bitrate, clock } from './format';

type Track = NonNullable<Activity['stream']['video']>;

const join = (parts: (string | false | undefined | null)[], between = ' ') => parts.filter(Boolean).join(between);

function Marked({ mark, about }: { mark: Key; about: Key }) {
  return (
    <span className="mark" title={t(about)}>
      {t(mark)}
    </span>
  );
}

const derived = <Marked mark="value.derived" about="value.derived.about" />;

export function stream(play: Activity): ReactNode {
  const { playMethod, transcodeSpeed, transcodeReasons } = play.stream;
  if (!playMethod) return null;
  return (
    <span title={transcodeReasons && t('card.reasons', { reasons: transcodeReasons.join(', ') })}>
      {known(`method.${playMethod}`, playMethod)}
      {transcodeSpeed !== undefined && (
        <>
          {' · '}
          {t('stream.speed', { speed: String(Number(transcodeSpeed.toFixed(2))) })} {derived}
        </>
      )}
    </span>
  );
}

export function container({ stream: s }: Activity): ReactNode {
  if (!s.container) return null;
  if (s.deliveredContainer && s.deliveredContainer !== s.container) {
    return t('container.converting', { from: s.container, to: s.deliveredContainer });
  }
  return s.deliveredContainer ? t('container.direct', { container: s.container }) : s.container;
}

export function bits({ stream: s }: Activity): ReactNode {
  if (s.bitsPerSecond === undefined) return null;
  return (
    <>
      {bitrate(s.bitsPerSecond)}{' '}
      <Marked mark={`value.estimated.${s.bitrateSource ?? 'source'}`} about="value.estimated.about" />
    </>
  );
}

// A track's decision, what the file has, and what is delivered if that differs.
function track(selected: Track | undefined, describe: (side: NonNullable<Track['source']>) => string) {
  if (!selected) return null;
  const decision = selected.decision && t(`decision.${selected.decision}`);
  const source = selected.source ? describe(selected.source) : '';
  const delivered = selected.delivered ? describe(selected.delivered) : '';
  const converted = selected.decision === 'transcode' || selected.decision === 'copy';
  const flow = join([source, converted && delivered && `→ ${delivered}`]);
  return join([decision, flow], ' · ') || null;
}

function marked(text: string | null, selected: Track | undefined, extra?: string): ReactNode {
  if (!text) return null;
  return (
    <>
      {join([text, extra], ' · ')}
      {selected?.derived && <> {derived}</>}
    </>
  );
}

export function video({ stream: s }: Activity): ReactNode {
  const text = track(s.video, (v) => join([v.codec, v.height !== undefined && `${v.height}p`, v.videoRangeType]));
  const hardware = s.serverHardwareSetting && t('video.hardware', { setting: s.serverHardwareSetting });
  return marked(text, s.video, hardware);
}

export function audio({ stream: s }: Activity): ReactNode {
  const text = track(s.audio, (a) =>
    join([
      a.language,
      a.codec,
      a.channelLayout ?? (a.channels !== undefined && t('audio.channels', { count: String(a.channels) })),
      a.spatialFormat === 'DolbyAtmos' && t('audio.atmos'),
    ]),
  );
  return marked(text, s.audio);
}

export function subtitle({ stream: s }: Activity): ReactNode {
  return marked(
    track(s.subtitle, (x) => join([x.language, x.codec])),
    s.subtitle,
  );
}

export function player(play: Activity): ReactNode {
  return join([join([play.client, play.clientVersion]), play.deviceName], ' · ') || null;
}

export function location(play: Activity): ReactNode {
  if (!play.network && !play.address) return null;
  const network = play.network && t(`network.${play.network}`);
  return (
    <span title={play.network === 'unknown' ? t('network.unknown.about') : undefined}>
      {join([network, play.address], ' · ')}
    </span>
  );
}

export function programme(play: Activity): ReactNode {
  const p = play.liveChannel?.program;
  if (!p?.title) return null;
  const times = p.start && p.end && `${clock(new Date(p.start))}–${clock(new Date(p.end))}`;
  return join([p.title, times], ' · ');
}

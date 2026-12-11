import { usePlay, type PlayDetail } from '../api/history';
import { known, t } from '../i18n';
import { Dialog } from './Dialog';
import { clock, duration } from './format';

type Stream = PlayDetail['streams'][number];

// What is shown of a side of a stream, of what Jellyfin reported.
function side(values: object): string {
  const { codec, height, channelLayout, channels, language } = values as Record<string, string | number | undefined>;
  const parts = [
    language,
    codec,
    height !== undefined && `${height}p`,
    channelLayout ?? (channels !== undefined && t('audio.channels', { count: String(channels) })),
  ];
  return parts.filter(Boolean).join(' · ') || t('value.notReported');
}

function Segment({ streams }: { streams: Stream[] }) {
  const [first] = streams;
  if (!first) return null;
  const reasons = [...new Set(streams.flatMap((s) => s.transcodeReasons))];
  const hardware = streams.find((s) => s.hardware)?.hardware;
  return (
    <section>
      <table>
        <caption>{t('detail.segment', { number: String(first.segment), from: clock(new Date(first.from)) })}</caption>
        <thead>
          <tr>
            <th scope="col">{t('detail.kind')}</th>
            <th scope="col">{t('detail.source')}</th>
            <th scope="col">{t('detail.delivered')}</th>
            <th scope="col">{t('detail.decision')}</th>
          </tr>
        </thead>
        <tbody>
          {streams.map((s) => (
            <tr key={s.kind}>
              <th scope="row">{known(`detail.${s.kind}`, s.kind)}</th>
              <td>{side(s.source)}</td>
              <td>{side(s.delivered)}</td>
              <td>{s.decision ? known(`decision.${s.decision}`, s.decision) : t('value.notReported')}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {reasons.length > 0 && <p>{t('detail.reasons', { reasons: reasons.join(', ') })}</p>}
      {hardware && <p>{t('detail.hardware', { setting: hardware })}</p>}
    </section>
  );
}

function Detail({ play }: { play: PlayDetail }) {
  const segments = [...new Set(play.streams.map((s) => s.segment))].sort((a, b) => a - b);
  return (
    <>
      {segments.length === 0 && <p className="muted">{t('value.notReported')}</p>}
      {segments.map((n) => (
        <Segment key={n} streams={play.streams.filter((s) => s.segment === n)} />
      ))}
      {play.unobservedMs > 0 && <p>{t('detail.unobserved', { time: duration(play.unobservedMs / 1000) })}</p>}
      {play.participants.length > 0 && <p>{t('detail.participants', { names: play.participants.join(', ') })}</p>}
    </>
  );
}

// Every segment a recorded play was streamed in.
export function PlayDialog({ id, close }: { id: string; close: () => void }) {
  const play = usePlay(id);
  return (
    <Dialog titleKey="info.title" close={close}>
      {play.isError && <p role="alert">{t('info.failed')}</p>}
      {play.data && <Detail play={play.data} />}
    </Dialog>
  );
}

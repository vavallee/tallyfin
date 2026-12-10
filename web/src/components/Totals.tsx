import type { Activity } from '../api/activity';
import { t, type Key } from '../i18n';
import { bitrate } from './format';

function sum(plays: Activity[]): string {
  const rates = plays.flatMap((p) => p.stream.bitsPerSecond ?? []);
  return rates.length ? bitrate(rates.reduce((a, b) => a + b, 0)) : '';
}

// The estimated bandwidth: in all, then to each side of the local network.
function bandwidth(plays: Activity[]): string {
  const side = (network: 'wan' | 'lan') => {
    const there = plays.filter((p) => p.network === network);
    return there.length > 0 && `${t(`network.${network}`)} ${sum(there) || t('value.unreported')}`;
  };
  const unreported = plays.filter((p) => p.stream.bitsPerSecond === undefined).length;
  if (unreported === plays.length && plays.length > 0) return t('value.notReported');
  const sides = [side('wan'), side('lan')];
  const missing = unreported > 0 && t('totals.unreported', { count: String(unreported) });
  return [sum(plays) || t('value.notReported'), ...sides, missing].filter(Boolean).join(' · ');
}

const METHODS: [Key, string][] = [
  ['totals.directPlay', 'DirectPlay'],
  ['totals.directStream', 'DirectStream'],
  ['totals.transcode', 'Transcode'],
];

export function Totals({ plays }: { plays: Activity[] }) {
  const entries: [Key, string][] = [
    ['totals.streams', String(plays.length)],
    ...METHODS.map(
      ([label, method]) => [label, String(plays.filter((p) => p.stream.playMethod === method).length)] as [Key, string],
    ),
    ['totals.bandwidth', bandwidth(plays)],
  ];
  return (
    <section aria-label={t('totals.label')}>
      <dl className="totals">
        {entries.map(([label, value]) => (
          <div key={label}>
            <dt>{t(label)}</dt>
            <dd>{value}</dd>
          </div>
        ))}
      </dl>
    </section>
  );
}

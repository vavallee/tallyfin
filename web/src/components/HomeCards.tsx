// The cards of the home page.
import { useId, type ReactNode } from 'react';

import { useCard, type Layout, type Peaks, type Rank } from '../api/home';
import { known, t, type Key } from '../i18n';
import { Artwork } from './Artwork';
import { day, duration } from './format';

type StatCard = Layout['statCards'][number];

function Card({ title, children }: { title: string; children: ReactNode }) {
  const heading = useId();
  return (
    <section className="panel" aria-labelledby={heading}>
      <h3 id={heading}>{title}</h3>
      {children}
    </section>
  );
}

const counted = (n: number, one: Key, many: Key) => (n === 1 ? t(one) : t(many, { count: String(n) }));

// What a row of a ranking is measured by.
function amount(rank: Rank, card: StatCard, metric: Layout['metric']): string {
  if (card.startsWith('popular_')) return counted(rank.users ?? 0, 'rank.user', 'rank.users');
  if (metric === 'duration') return duration(rank.durationMs / 1000);
  return counted(rank.plays, 'rank.play', 'rank.plays');
}

const empty = () => <p className="muted">{t('rank.none')}</p>;

type Ranking = Exclude<StatCard, 'last_watched' | 'most_concurrent'>;

function Ranks({ card, layout }: { card: Ranking; layout: Layout }) {
  const ranks = useCard(card, layout).data;
  if (!ranks) return null;
  if (ranks.length === 0) return empty();
  return (
    <ol>
      {ranks.map((rank) => (
        <li key={`${rank.serverId ?? 0} ${rank.id}`}>
          <span>{rank.name}</span> <span className="muted">{amount(rank, card, layout.metric)}</span>
        </li>
      ))}
    </ol>
  );
}

function LastWatched({ layout }: { layout: Layout }) {
  const plays = useCard('last_watched', layout).data;
  if (!plays) return null;
  if (plays.length === 0) return empty();
  return (
    <ol>
      {plays.map((play) => (
        <li key={`${play.at} ${play.user} ${play.itemId}`}>
          <span>{[play.series, play.name].filter(Boolean).join(' · ')}</span>{' '}
          <span className="muted">{`${play.user} · ${day(new Date(play.at))}`}</span>
        </li>
      ))}
    </ol>
  );
}

const PEAKS: [Key, keyof Peaks][] = [
  ['peak.all', 'all'],
  ['decision.direct_play', 'directPlay'],
  ['decision.copy', 'copy'],
  ['decision.transcode', 'transcode'],
];

function Concurrent({ layout }: { layout: Layout }) {
  const peaks = useCard('most_concurrent', layout).data;
  if (!peaks) return null;
  return (
    <dl className="totals">
      {PEAKS.map(([label, side]) => (
        <div key={side}>
          <dt>{t(label)}</dt>
          <dd>{peaks[side].count}</dd>
        </div>
      ))}
    </dl>
  );
}

export function Statistics({ layout }: { layout: Layout }) {
  return (
    <div className="cards">
      {layout.statCards.map((card) => (
        <Card key={card} title={t(`card.${card}`)}>
          {card === 'last_watched' && <LastWatched layout={layout} />}
          {card === 'most_concurrent' && <Concurrent layout={layout} />}
          {card !== 'last_watched' && card !== 'most_concurrent' && <Ranks card={card} layout={layout} />}
        </Card>
      ))}
    </div>
  );
}

export function Libraries({ layout }: { layout: Layout }) {
  const libraries = useCard('libraries', layout).data;
  if (libraries?.length === 0) return <p className="muted">{t('home.libraries.none')}</p>;
  return (
    <div className="cards">
      {libraries
        ?.filter((l) => !layout.hiddenLibraries.includes(l.id))
        .map((library) => (
          <Card key={library.id} title={library.name}>
            <dl className="totals">
              {Object.entries(library.counts).map(([kind, count]) => (
                <div key={kind}>
                  <dt>{known(`count.${kind}`, kind)}</dt>
                  <dd>{count}</dd>
                </div>
              ))}
            </dl>
          </Card>
        ))}
    </div>
  );
}

export function RecentlyAdded({ layout }: { layout: Layout }) {
  const added = useCard('recently_added', layout).data;
  if (!added) return null;
  if (added.length === 0) return <p className="muted">{t('home.added.none')}</p>;
  return (
    <ul className="posters">
      {added.map((item) => (
        <li key={`${item.serverId} ${item.itemId}`}>
          <Artwork server={item.serverId} item={item.itemId} />
          <span>{item.name}</span>
          <span className="muted">{[item.series, item.library, day(new Date(item.at))].filter(Boolean).join(' · ')}</span>
        </li>
      ))}
    </ul>
  );
}

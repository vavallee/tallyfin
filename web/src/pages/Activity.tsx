import type { Activity as LivePlay, Live } from '../api/activity';
import { Failure } from '../components/Failure';
import { PlayCard } from '../components/PlayCard';
import { Totals } from '../components/Totals';
import { t } from '../i18n';

export function Activity({ live, admin }: { live: Live; admin: boolean }) {
  const { list, ignored } = live;
  if (list.isError) return <Failure error={list.error} retry={() => void list.refetch()} />;
  return (
    <>
      <h1>{t('activity.title')}</h1>
      {list.data ? <Plays plays={list.data} asOf={list.dataUpdatedAt} admin={admin} ignored={ignored} /> : <p>{t('app.loading')}</p>}
    </>
  );
}

interface Props {
  plays: LivePlay[];
  asOf: number;
  admin: boolean;
  ignored: Live['ignored'];
}

function Plays({ plays, asOf, admin, ignored }: Props) {
  return (
    <>
      <Totals plays={plays} />
      {plays.length === 0 && <p className="muted">{t('activity.none')}</p>}
      <div className="cards">
        {plays.map((play) => (
          <PlayCard key={play.id} play={play} asOf={asOf} admin={admin} ignored={ignored.has(play.id)} />
        ))}
      </div>
    </>
  );
}

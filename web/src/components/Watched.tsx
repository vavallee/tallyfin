import type { Play } from '../api/history';
import { t } from '../i18n';

// A circle filled by the quarter.
const SLICES = ['', 'M12 12V3A9 9 0 0 1 21 12z', 'M12 12V3A9 9 0 0 1 12 21z', 'M12 12V3A9 9 0 1 1 3 12z'];
const WHOLE = 'M12 3a9 9 0 1 1 0 18a9 9 0 1 1 0-18z';

export function Watched({ play }: { play: Pick<Play, 'watched' | 'percent'> }) {
  const quarters = play.watched ? 4 : Math.min(3, Math.floor((play.percent ?? 0) / 25));
  let name = t('history.watched.part', { percent: String(quarters * 25) });
  if (play.watched) name = t('history.watched.all');
  else if (play.percent === null) name = t('history.watched.unknown');
  return (
    <svg className="watched" viewBox="0 0 24 24" role="img" aria-label={name}>
      <circle cx="12" cy="12" r="9" />
      <path d={quarters === 4 ? WHOLE : SLICES[quarters]} />
    </svg>
  );
}

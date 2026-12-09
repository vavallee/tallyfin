import { ApiError } from '../api/client';
import { t } from '../i18n';

export function Failure({ error, retry }: { error: unknown; retry: () => void }) {
  const reference = error instanceof ApiError ? error.requestId : '';
  return (
    <main className="centred">
      <div role="alert">
        <p>{t('error.title')}</p>
        {reference && <p className="muted">{t('error.reference', { id: reference })}</p>}
      </div>
      <button type="button" onClick={retry}>
        {t('error.retry')}
      </button>
    </main>
  );
}

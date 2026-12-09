import { t } from '../i18n';

export function Activity() {
  return (
    <>
      <h1>{t('activity.title')}</h1>
      <p className="muted">{t('activity.pending')}</p>
    </>
  );
}

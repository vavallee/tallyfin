import { Logo } from '../components/Logo';
import { t } from '../i18n';

export function Setup() {
  return (
    <main className="centred">
      <Logo className="sign-in-logo" />
      <h1>{t('setup.title')}</h1>
      <p className="muted">{t('setup.pending')}</p>
    </main>
  );
}

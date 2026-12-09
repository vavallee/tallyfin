import { Logo } from '../components/Logo';
import { t } from '../i18n';

export function SignIn() {
  return (
    <main className="centred">
      <Logo className="sign-in-logo" />
      <h1>{t('signIn.title')}</h1>
      <p className="muted">{t('signIn.pending')}</p>
    </main>
  );
}

import { useSignIn } from '../api/account';
import { ApiError } from '../api/client';
import { Field } from '../components/Field';
import { Form } from '../components/Form';
import { Logo } from '../components/Logo';
import { t } from '../i18n';

function failure(error: unknown): string {
  const status = error instanceof ApiError ? error.status : 0;
  if (status === 401) return t('signIn.wrong');
  return status === 429 ? t('signIn.limited') : t('signIn.failed');
}

// A password is the one method there is; others appear here when enabled.
export function SignIn() {
  const signIn = useSignIn();
  return (
    <main className="centred">
      <Logo className="sign-in-logo" />
      <h1>{t('signIn.title')}</h1>
      <Form send={(v) => signIn(v('username'), v('password'))} button="signIn.send" failure={failure}>
        <Field labelKey="form.username" name="username" autoComplete="username" />
        <Field labelKey="form.password" name="password" type="password" autoComplete="current-password" />
      </Form>
    </main>
  );
}

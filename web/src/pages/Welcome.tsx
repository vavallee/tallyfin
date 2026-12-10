// The first run: the owner account, then the first server.
import { useState } from 'react';
import { Link } from 'react-router';

import { useSignIn } from '../api/account';
import { ApiError, client, unwrap } from '../api/client';
import type { components } from '../api/schema.gen';
import { Field } from '../components/Field';
import { Form } from '../components/Form';
import { Logo } from '../components/Logo';
import { t } from '../i18n';

const failure = (error: unknown) => (error instanceof ApiError && error.detail) || t('setup.failed');

export function OwnerSetup() {
  const signIn = useSignIn();
  const create = async (v: (name: string) => string) => {
    const owner = { username: v('username'), password: v('password') };
    await unwrap(client.POST('/api/v1/setup', { body: { setupToken: v('setupToken'), ...owner } }));
    await signIn(owner.username, owner.password);
  };
  return (
    <main className="centred">
      <Logo className="sign-in-logo" />
      <h1>{t('setup.title')}</h1>
      <p className="muted">{t('setup.owner.about')}</p>
      <Form send={create} button="setup.owner.send" failure={failure}>
        <Field labelKey="setup.owner.token" name="setupToken" autoComplete="off" />
        <Field labelKey="form.username" name="username" autoComplete="username" />
        <Field labelKey="form.password" name="password" type="password" autoComplete="new-password" />
      </Form>
    </main>
  );
}

export function ServerSetup() {
  const [added, setAdded] = useState<components['schemas']['Server']>();
  const add = async (v: (name: string) => string) => {
    setAdded(await unwrap(client.POST('/api/v1/servers', { body: { url: v('url'), apiKey: v('apiKey') } })));
  };
  return (
    <>
      <h1>{t('setup.server.title')}</h1>
      {added ? (
        <>
          <p role="status">{t('setup.server.connected', { name: added.serverName, version: added.version })}</p>
          {added.warnings.includes('plaintext_to_public_address') && <p role="alert">{t('setup.server.plaintext')}</p>}
          <Link to="/">{t('setup.server.done')}</Link>
        </>
      ) : (
        <>
          <p className="muted">{t('setup.server.about')}</p>
          <Form send={add} button="setup.server.send" failure={failure}>
            <Field labelKey="setup.server.url" name="url" type="url" />
            <Field labelKey="setup.server.key" name="apiKey" type="password" autoComplete="off" />
          </Form>
          <Link to="/">{t('setup.server.skip')}</Link>
        </>
      )}
    </>
  );
}

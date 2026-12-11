import { useEffect } from 'react';
import { NavLink, Route, Routes } from 'react-router';

import { useSignOut } from '../api/account';
import { useActivity } from '../api/activity';
import type { Account } from '../api/client';
import { Logo } from '../components/Logo';
import { t } from '../i18n';
import { Activity } from '../pages/Activity';
import { History } from '../pages/History';
import { NotFound } from '../pages/NotFound';
import { ServerSetup } from '../pages/Welcome';

// The frame around every page of a signed-in account.
export function Shell({ account }: { account: Account }) {
  const signOut = useSignOut();
  const live = useActivity();
  const streams = live.list.data?.length ?? 0;
  const admin = account.role === 'admin';

  // The number of streams is read from the tab, whichever page is open.
  useEffect(() => {
    document.title = streams > 0 ? `(${streams}) ${t('app.name')}` : t('app.name');
    return () => {
      document.title = t('app.name');
    };
  }, [streams]);

  return (
    <div className="shell">
      <a className="skip" href="#content">
        {t('app.skip')}
      </a>
      <header className="bar">
        <Logo className="bar-logo" />
        <nav aria-label={t('nav.label')}>
          <NavLink to="/" end>
            {t('nav.activity')}
          </NavLink>
          <NavLink to="/history">{t('nav.history')}</NavLink>
        </nav>
        <button type="button" className="sign-out" onClick={() => void signOut()}>
          {t('nav.signOut')}
        </button>
      </header>
      <main id="content" className="content">
        <Routes>
          <Route path="/" element={<Activity live={live} admin={admin} />} />
          <Route path="/history" element={<History role={account.role} />} />
          {admin && <Route path="/welcome" element={<ServerSetup />} />}
          <Route path="*" element={<NotFound />} />
        </Routes>
      </main>
    </div>
  );
}

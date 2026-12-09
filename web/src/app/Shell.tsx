import { NavLink, Route, Routes } from 'react-router';

import { Logo } from '../components/Logo';
import { t } from '../i18n';
import { Activity } from '../pages/Activity';
import { NotFound } from '../pages/NotFound';

// The frame around every page of a signed-in account.
export function Shell() {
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
        </nav>
      </header>
      <main id="content" className="content">
        <Routes>
          <Route path="/" element={<Activity />} />
          <Route path="*" element={<NotFound />} />
        </Routes>
      </main>
    </div>
  );
}

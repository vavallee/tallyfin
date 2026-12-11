import { useId, useState, type ReactNode } from 'react';

import type { Live } from '../api/activity';
import type { Account } from '../api/client';
import { useLayout, type Layout } from '../api/home';
import { Customise } from '../components/Customise';
import { Failure } from '../components/Failure';
import { Libraries, RecentlyAdded, Statistics } from '../components/HomeCards';
import { t } from '../i18n';
import { Activity } from './Activity';

function Section({ title, children }: { title: string; children: ReactNode }) {
  const heading = useId();
  return (
    <section aria-labelledby={heading}>
      <h2 id={heading}>{title}</h2>
      {children}
    </section>
  );
}

function sectionOf(name: Layout['sections'][number], layout: Layout, live: Live, admin: boolean): ReactNode {
  switch (name) {
    case 'activity':
      return (
        <Section title={t('section.activity')}>
          <Activity live={live} admin={admin} />
        </Section>
      );
    case 'statistics':
      return (
        <Section title={t('home.statistics', { days: String(layout.days) })}>
          <Statistics layout={layout} />
        </Section>
      );
    case 'libraries':
      return (
        <Section title={t('home.libraries')}>
          <Libraries layout={layout} />
        </Section>
      );
    case 'recently_added':
      return (
        <Section title={t('home.added')}>
          <RecentlyAdded layout={layout} />
        </Section>
      );
  }
}

export function Home({ live, role }: { live: Live; role: Account['role'] }) {
  const layout = useLayout();
  const [customising, setCustomising] = useState(false);
  if (layout.isError) return <Failure error={layout.error} retry={() => void layout.refetch()} />;
  if (!layout.data) return <p>{t('app.loading')}</p>;
  const admin = role === 'admin';
  return (
    <>
      <div className="controls">
        <h1>{t('nav.home')}</h1>
        {admin && (
          <button type="button" className="sign-out" onClick={() => setCustomising(true)}>
            {t('home.customise')}
          </button>
        )}
      </div>
      {layout.data.sections.map((name) => (
        <div key={name}>{sectionOf(name, layout.data, live, admin)}</div>
      ))}
      {customising && <Customise layout={layout.data} close={() => setCustomising(false)} />}
    </>
  );
}

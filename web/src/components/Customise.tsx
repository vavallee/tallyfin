import { useState, type FormEvent } from 'react';

import { SECTIONS, STAT_CARDS, useCard, useSaveLayout, type Layout } from '../api/home';
import { t } from '../i18n';
import { Dialog } from './Dialog';

type Section = Layout['sections'][number];

function Check({ label, checked, toggle }: { label: string; checked: boolean; toggle: () => void }) {
  return (
    <label className="check">
      <input type="checkbox" checked={checked} onChange={toggle} />
      {label}
    </label>
  );
}

const toggled = <T,>(list: T[], item: T) => (list.includes(item) ? list.filter((i) => i !== item) : [...list, item]);

// The sections, shown or not, in the order they will be in.
function Sections({ draft, change }: { draft: Draft; change: (next: Partial<Draft>) => void }) {
  const move = (at: number, by: number) => {
    const order = [...draft.order];
    const [section] = order.splice(at, 1);
    if (section) order.splice(at + by, 0, section);
    change({ order });
  };
  return (
    <fieldset>
      <legend>{t('home.customise.sections')}</legend>
      {draft.order.map((section, at) => {
        const name = t(`section.${section}`);
        return (
          <div key={section} className="controls">
            <Check
              label={name}
              checked={draft.shown.includes(section)}
              toggle={() => change({ shown: toggled(draft.shown, section) })}
            />
            <button type="button" aria-label={t('home.customise.up', { name })} disabled={at === 0} onClick={() => move(at, -1)}>
              {t('home.customise.up.mark')}
            </button>
            <button
              type="button"
              aria-label={t('home.customise.down', { name })}
              disabled={at === draft.order.length - 1}
              onClick={() => move(at, 1)}
            >
              {t('home.customise.down.mark')}
            </button>
          </div>
        );
      })}
    </fieldset>
  );
}

interface Draft extends Omit<Layout, 'sections'> {
  order: Section[];
  shown: Section[];
}

function Libraries({ draft, change }: { draft: Draft; change: (next: Partial<Draft>) => void }) {
  const libraries = useCard('libraries', draft as unknown as Layout).data ?? [];
  return (
    <fieldset>
      <legend>{t('home.customise.libraries')}</legend>
      {libraries.map((l) => (
        <Check
          key={l.id}
          label={l.name}
          checked={!draft.hiddenLibraries.includes(l.id)}
          toggle={() => change({ hiddenLibraries: toggled(draft.hiddenLibraries, l.id) })}
        />
      ))}
    </fieldset>
  );
}

function Measures({ draft, change }: { draft: Draft; change: (next: Partial<Draft>) => void }) {
  return (
    <>
      <label>
        {t('home.customise.days')}
        <input type="number" min={1} max={3660} required value={draft.days || ''} onChange={(e) => change({ days: Number(e.target.value) })} />
      </label>
      <label>
        {t('home.customise.metric')}
        <select value={draft.metric} onChange={(e) => change({ metric: e.target.value as Layout['metric'] })}>
          <option value="plays">{t('metric.plays')}</option>
          <option value="duration">{t('metric.duration')}</option>
        </select>
      </label>
      <label>
        {t('home.customise.rows')}
        <input type="number" min={1} max={50} required value={draft.rows || ''} onChange={(e) => change({ rows: Number(e.target.value) })} />
      </label>
    </>
  );
}

export function Customise({ layout, close }: { layout: Layout; close: () => void }) {
  const [draft, setDraft] = useState<Draft>(() => ({
    ...layout,
    shown: layout.sections,
    order: [...layout.sections, ...SECTIONS.filter((s) => !layout.sections.includes(s))],
  }));
  const change = (next: Partial<Draft>) => setDraft((before) => ({ ...before, ...next }));
  const save = useSaveLayout(close);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    const { order, shown, ...rest } = draft;
    save.mutate({
      ...rest,
      sections: order.filter((s) => shown.includes(s)),
      statCards: STAT_CARDS.filter((c) => rest.statCards.includes(c)),
    });
  };
  return (
    <Dialog titleKey="home.customise.title" close={close}>
      <form className="form" onSubmit={submit}>
        <Sections draft={draft} change={change} />
        <fieldset>
          <legend>{t('home.customise.cards')}</legend>
          {STAT_CARDS.map((card) => (
            <Check
              key={card}
              label={t(`card.${card}`)}
              checked={draft.statCards.includes(card)}
              toggle={() => change({ statCards: toggled(draft.statCards, card) })}
            />
          ))}
        </fieldset>
        <Libraries draft={draft} change={change} />
        <Measures draft={draft} change={change} />
        {save.isError && <p role="alert">{t('home.customise.failed')}</p>}
        <button type="submit" disabled={save.isPending}>
          {t('home.customise.save')}
        </button>
      </form>
    </Dialog>
  );
}

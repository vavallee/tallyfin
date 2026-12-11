import type { FormEvent } from 'react';
import { useSearchParams } from 'react-router';

import type { Account } from '../api/client';
import { useLibraries, type PlaysQuery } from '../api/history';
import { HistoryTable } from '../components/HistoryTable';
import { t, type Key } from '../i18n';

const CLASSES = ['movie', 'episode', 'track', 'audiobook', 'book', 'music_video', 'video', 'livetv'] as const;
const DECISIONS = ['direct_play', 'copy', 'transcode'] as const;
// The filters an address of the page may carry; the last three are for links
// to the history of an item and of what is part of it.
const TEXTS = ['user', 'mediaType', 'decision', 'after', 'before', 'search', 'itemId', 'parentId', 'grandparentId'];
const NUMBERS = ['libraryId', 'userId'];

function queryOf(params: URLSearchParams): PlaysQuery {
  const entries = [...params].filter(([name, value]) => value && [...TEXTS, ...NUMBERS].includes(name));
  return Object.fromEntries(entries.map(([name, value]) => [name, NUMBERS.includes(name) ? Number(value) : value]));
}

function Choice({ name, labelKey, value, options }: { name: string; labelKey: Key; value: string; options: [string, string][] }) {
  return (
    <label>
      {t(labelKey)}
      <select name={name} defaultValue={value}>
        <option value="">{t('filter.any')}</option>
        {options.map(([option, text]) => (
          <option key={option} value={option}>
            {text}
          </option>
        ))}
      </select>
    </label>
  );
}

function Text({ name, labelKey, value, type = 'text' }: { name: string; labelKey: Key; value: string; type?: string }) {
  return (
    <label>
      {t(labelKey)}
      <input name={name} type={type} defaultValue={value} maxLength={200} />
    </label>
  );
}

function Filters({ params, apply }: { params: URLSearchParams; apply: (next: URLSearchParams) => void }) {
  const libraries = useLibraries().data ?? [];
  const of = (name: string) => params.get(name) ?? '';
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const next = new URLSearchParams(params);
    for (const [name, value] of new FormData(e.currentTarget)) {
      if (typeof value === 'string' && value) next.set(name, value);
      else next.delete(name);
    }
    apply(next);
  };
  return (
    <form className="filters" aria-label={t('filter.label')} onSubmit={submit}>
      <Text name="user" labelKey="filter.user" value={of('user')} />
      <Choice name="mediaType" labelKey="filter.mediaType" value={of('mediaType')} options={CLASSES.map((c) => [c, t(`class.${c}`)])} />
      <Choice name="decision" labelKey="filter.decision" value={of('decision')} options={DECISIONS.map((d) => [d, t(`decision.${d}`)])} />
      {/* Drawn again once the libraries are read, so that the chosen one shows. */}
      <Choice
        key={libraries.length}
        name="libraryId"
        labelKey="filter.library"
        value={of('libraryId')}
        options={libraries.map((l) => [String(l.id), l.name])}
      />
      <Text name="after" labelKey="filter.after" value={of('after')} type="date" />
      <Text name="before" labelKey="filter.before" value={of('before')} type="date" />
      <Text name="search" labelKey="filter.search" value={of('search')} type="search" />
      <button type="submit">{t('filter.apply')}</button>
      <button type="button" onClick={() => apply(new URLSearchParams())}>
        {t('filter.clear')}
      </button>
    </form>
  );
}

export function History({ role }: { role: Account['role'] }) {
  const [params, setParams] = useSearchParams();
  const address = params.toString();
  return (
    <>
      <h1>{t('history.title')}</h1>
      {/* A new address is a new form and a table back on its first page. */}
      <Filters key={`filters ${address}`} params={params} apply={setParams} />
      <HistoryTable key={address} query={queryOf(params)} role={role} />
    </>
  );
}

import { Fragment, useState } from 'react';

import type { Account } from '../api/client';
import { useDelete, usePlays, type Play, type PlaysQuery, type Sort } from '../api/history';
import { t } from '../i18n';
import { Dialog } from './Dialog';
import { Failure } from './Failure';
import { duration } from './format';
import { COLUMNS, name, type Column } from './historyColumns';
import { PlayDialog } from './PlayDialog';

const PAGE = 25;

interface Order {
  sort: Sort;
  order: 'asc' | 'desc';
}

// The parts of a group, under its row.
function Parts({ group, columns, show }: { group: string; columns: Column[]; show: (play: Play) => void }) {
  const parts = usePlays({
    groupId: group,
    grouping: false,
    includeArchived: true,
    sort: 'started',
    order: 'asc',
    limit: 200,
  });
  return parts.data?.items.map((part) => (
    <tr key={part.id} className="part">
      <td />
      {columns.map((c) => (
        <td key={c.label}>{c.cell(part, show)}</td>
      ))}
    </tr>
  ));
}

function Headings({ columns, order, sortBy }: { columns: Column[]; order: Order; sortBy: (sort: Sort) => void }) {
  const direction = order.order === 'asc' ? 'ascending' : 'descending';
  return (
    <tr>
      <th scope="col" aria-label={t('history.actions')} />
      {columns.map(({ label, sort }) => (
        <th key={label} scope="col" aria-sort={sort === order.sort ? direction : undefined}>
          {sort ? (
            <button type="button" className="link" onClick={() => sortBy(sort)}>
              {t(label)}
            </button>
          ) : (
            t(label)
          )}
        </th>
      ))}
    </tr>
  );
}

interface RowProps {
  play: Play;
  columns: Column[];
  show: (play: Play) => void;
  // Set in edit mode.
  selected?: boolean;
  select: (play: Play) => void;
}

function Row({ play, columns, show, selected, select }: RowProps) {
  const [open, setOpen] = useState(false);
  const group = play.groupCount > 1 ? play.groupId : undefined;
  return (
    <Fragment>
      <tr>
        <td>
          {selected !== undefined && !play.open && (
            <input
              type="checkbox"
              aria-label={t('history.select', { title: name(play) })}
              checked={selected}
              onChange={() => select(play)}
            />
          )}
          {group && (
            <button type="button" className="link" aria-expanded={open} onClick={() => setOpen(!open)}>
              {open ? t('history.parts.hide') : t('history.parts.show', { count: String(play.groupCount) })}
            </button>
          )}
        </td>
        {columns.map((c) => (
          <td key={c.label}>{c.cell(play, show)}</td>
        ))}
      </tr>
      {open && group && <Parts group={group} columns={columns} show={show} />}
    </Fragment>
  );
}

function Confirm({ plays, close, done }: { plays: Play[]; close: () => void; done: () => void }) {
  const remove = useDelete(done);
  return (
    <Dialog titleKey="history.delete.title" close={close}>
      <p>{t('history.delete.about')}</p>
      {remove.isError && <p role="alert">{t('history.delete.failed')}</p>}
      <button type="button" disabled={remove.isPending} onClick={() => remove.mutate(plays.flatMap((p) => p.playIds))}>
        {t('history.delete.confirm')}
      </button>
    </Dialog>
  );
}

// Choosing rows to delete, for an administrator.
function useSelection() {
  const [editing, setEditing] = useState(false);
  const [chosen, setChosen] = useState<ReadonlyMap<string, Play>>(new Map());
  const [confirming, setConfirming] = useState(false);
  const clear = () => {
    setChosen(new Map());
    setConfirming(false);
  };
  const toggle = () => {
    setEditing(!editing);
    clear();
  };
  const select = (play: Play) =>
    setChosen((before) => {
      const next = new Map(before);
      if (!next.delete(play.id)) next.set(play.id, play);
      return next;
    });
  return { editing, chosen, confirming, setConfirming, toggle, select, clear };
}

type Selection = ReturnType<typeof useSelection>;

function Editing({ selection }: { selection: Selection }) {
  const { editing, chosen, confirming, setConfirming, toggle, clear } = selection;
  const count = chosen.size;
  return (
    <div className="controls">
      <button type="button" onClick={toggle}>
        {editing ? t('history.edit.done') : t('history.edit')}
      </button>
      {count > 0 && (
        <button type="button" onClick={() => setConfirming(true)}>
          {count === 1 ? t('history.delete.one') : t('history.delete.many', { count: String(count) })}
        </button>
      )}
      {confirming && <Confirm plays={[...chosen.values()]} close={() => setConfirming(false)} done={clear} />}
    </div>
  );
}

function Pages({ offset, filtered, go }: { offset: number; filtered: number; go: (offset: number) => void }) {
  return (
    <div className="controls">
      <button type="button" disabled={offset === 0} onClick={() => go(offset - PAGE)}>
        {t('history.previous')}
      </button>
      <button type="button" disabled={offset + PAGE >= filtered} onClick={() => go(offset + PAGE)}>
        {t('history.next')}
      </button>
    </div>
  );
}

// A table of the plays a query selects: the history page, and the history of
// one user, library or item.
export function HistoryTable({ query, role }: { query: PlaysQuery; role: Account['role'] }) {
  const [order, setOrder] = useState<Order>({ sort: 'date', order: 'desc' });
  const [offset, setOffset] = useState(0);
  const [shown, setShown] = useState<Play>();
  const selection = useSelection();
  const plays = usePlays({ ...query, ...order, offset, limit: PAGE });
  const columns = COLUMNS.filter((c) => role !== 'user' || !c.address);

  const go = (next: number) => {
    setOffset(next);
    selection.clear();
  };
  const sortBy = (sort: Sort) => {
    setOrder({ sort, order: order.sort === sort && order.order === 'desc' ? 'asc' : 'desc' });
    go(0);
  };

  if (plays.isError) return <Failure error={plays.error} retry={() => void plays.refetch()} />;
  if (!plays.data) return <p>{t('app.loading')}</p>;
  const { items, total, filtered, durationMs, filteredDurationMs } = plays.data;
  const totals = {
    total: String(total),
    filtered: String(filtered),
    duration: duration(durationMs / 1000),
    filteredDuration: duration(filteredDurationMs / 1000),
  };
  return (
    <>
      {role === 'admin' && <Editing selection={selection} />}
      <div className="scroll">
        <table className="history" aria-label={t('history.title')}>
          <thead>
            <Headings columns={columns} order={order} sortBy={sortBy} />
          </thead>
          <tbody>
            {items.map((play) => (
              <Row
                key={play.id}
                play={play}
                columns={columns}
                show={setShown}
                selected={selection.editing ? selection.chosen.has(play.id) : undefined}
                select={selection.select}
              />
            ))}
          </tbody>
        </table>
      </div>
      {items.length === 0 && <p className="muted">{t('history.none')}</p>}
      <p className="muted">{t('history.totals', totals)}</p>
      <Pages offset={offset} filtered={filtered} go={go} />
      {shown && <PlayDialog id={shown.id} close={() => setShown(undefined)} />}
    </>
  );
}

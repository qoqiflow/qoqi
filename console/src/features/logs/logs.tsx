import { ChoiceSelect } from '@/components/ui/select';
import { useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import {
  ArrowRight,
  Check,
  ChevronDown,
  CircleAlert,
  Clock3,
  CornerDownRight,
  Inbox,
  ListFilter,
  Pause,
  Play,
  Terminal,
} from 'lucide-react';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { changeQuery, dateBounds, Dates, Paging, SearchInput } from '@/components/paging';
import { useHistory } from '@/lib/queries';
import { clock } from '@/lib/time';
import type { JournalEntry } from '@/lib/types';
import { cn } from '@/lib/utils';
import { TraceDetails } from './trace';

const kinds: Record<string, string> = {
  start: 'Started',
  run: 'Worker',
  stage: 'Stage',
  step: 'Step dispatched',
  completed: 'Step completed',
  pending: 'Pending',
  retry: 'Retry',
  error: 'Step error',
  message: 'Inbox message',
  output: 'Output',
  trace: 'Trace',
  instance: 'State',
  cancel: 'Cancellation',
  resume: 'Resumed',
  end: 'Ended',
  answer: 'Manual answer',
};

function Entry({ event, compact }: { event: JournalEntry; compact: boolean }) {
  const { id, kind, label, key, at } = event;
  const bad = kind === 'error' || (kind === 'instance' && /^(stopped|failed)/.test(label));
  const good = kind === 'completed' || (kind === 'instance' && label.startsWith('done'));
  const Icon = bad
    ? CircleAlert
    : good
      ? Check
      : kind === 'message'
        ? Inbox
        : kind === 'output'
          ? Terminal
          : kind === 'step'
            ? ArrowRight
            : kind === 'instance'
              ? Clock3
              : CornerDownRight;
  return (
    <li className="relative grid grid-cols-[1.75rem_minmax(0,1fr)] gap-3 pb-5 last:pb-0 before:absolute before:top-7 before:bottom-0 before:left-3.5 before:border-l before:border-border last:before:hidden">
      <span
        className={cn(
          'grid size-7 place-items-center rounded-full bg-primary/10 text-primary',
          bad && 'bg-destructive/10 text-destructive',
          good && 'bg-success/10 text-success',
          kind === 'output' && 'bg-muted text-muted-foreground',
        )}
      >
        <Icon className="size-3.5" />
      </span>
      <div className="min-w-0 pt-1">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs">
          <span className="font-semibold">{kinds[kind] ?? kind}</span>
          {!compact && id && (
            <Link to={'/instances/' + encodeURIComponent(id)} className="truncate font-mono text-primary hover:underline">
              {id}
            </Link>
          )}
          {!compact && event.session && (
            <Link
              to={'/logs?source=program&session=' + encodeURIComponent(event.session)}
              title={'View program session ' + event.session}
              className="truncate font-mono text-primary hover:underline"
            >
              Session {event.session.slice(0, 8)}
            </Link>
          )}
          <time title={new Date(at).toISOString()} className="ml-auto text-muted-foreground">
            {clock(at)}
            {new Date(at).toDateString() === new Date().toDateString() && '.' + String(at % 1000).padStart(3, '0')}
          </time>
        </div>
        {kind === 'trace' ? (
          <TraceDetails label={label} />
        ) : (
          <p
            className={cn(
              'mt-1 text-sm whitespace-pre-wrap text-muted-foreground [overflow-wrap:anywhere]',
              kind === 'output' && 'rounded-md bg-muted/60 p-2 font-mono text-xs text-foreground',
              bad && 'text-destructive',
            )}
          >
            {kind === 'instance' ? label.replace(/wakes (\S+)$/, (_, at) => 'wakes ' + clock(at)) : label}
          </p>
        )}
        {key && (
          <details className="mt-1 text-xs text-muted-foreground">
            <summary className="cursor-pointer">Step key</summary>
            <code className="break-all">{key}</code>
          </details>
        )}
      </div>
    </li>
  );
}

export function Timeline({ id, birth, output = false }: { id?: string; birth?: string; output?: boolean }) {
  const [url, setURL] = useSearchParams();
  const [local, setLocal] = useState(new URLSearchParams());
  const [paused, setPaused] = useState(false);
  const params = id ? local : url;
  const update = (p: URLSearchParams) => (id ? setLocal(p) : setURL(p, { replace: true }));
  const set = (k: string, v: string) => update(changeQuery(params, k, v));
  const query = dateBounds(params);
  const session = params.get('session');
  const source = params.get('source') ?? '';
  const selectSource = (value: string) => {
    const next = changeQuery(params, 'source', value);
    next.delete('session');
    if (value === 'program') {
      next.delete('instance');
      next.delete('kind');
    }
    update(next);
  };
  if (id) {
    query.set('instance', id);
    query.set('limit', '15');
    if (birth) query.set('birth', birth);
    if (output) query.set('kind', 'output');
  }
  const events = useHistory(query, !paused && !params.has('cursor'));
  return (
    <section className="surface overflow-hidden">
      <div className="flex flex-wrap items-center gap-2 border-b p-4">
        <SearchInput
          value={params.get('q') ?? ''}
          onChange={(v) => set('q', v)}
          placeholder={output ? 'Search output' : id ? 'Search timeline' : 'Search events or execution IDs'}
        />
        {!id && (
          <ChoiceSelect
            label="Source"
            value={source}
            onChange={selectSource}
            options={[
              { value: '', label: 'All sources' },
              { value: 'flow', label: 'Flows' },
              { value: 'program', label: 'Programs' },
            ]}
          />
        )}
        {session && !id && (
          <Button size="sm" variant="secondary" title={session} onClick={() => set('session', '')}>
            Session {session.slice(0, 8)} ×
          </Button>
        )}
        {!output && source !== 'program' && (
          <ChoiceSelect
            label="Event type"
            value={params.get('kind') ?? ''}
            onChange={(v) => set('kind', v)}
            options={[{ value: '', label: 'All events' }, ...Object.entries(kinds).map(([value, label]) => ({ value, label }))]}
          />
        )}
        {!id && (
          <Button variant="outline" disabled={params.has('cursor')} onClick={() => setPaused(!paused)}>
            {paused ? <Play /> : <Pause />}
            {paused ? 'Resume' : 'Pause'}
          </Button>
        )}
        {!id && (
          <details className="w-full text-sm">
            <summary className="flex cursor-pointer items-center gap-2 text-xs font-semibold text-muted-foreground">
              <ListFilter className="size-4" /> {source === 'program' ? 'Filter by date' : 'Filter by execution or date'} <ChevronDown className="size-3" />
            </summary>
            <div className="mt-3 grid items-end gap-3 sm:grid-cols-3">
              {source !== 'program' && (
                <label className="grid gap-1 text-xs font-semibold text-muted-foreground">
                  Execution ID
                  <Input value={params.get('instance') ?? ''} onChange={(e) => set('instance', e.target.value)} />
                </label>
              )}
              <Dates params={params} set={set} />
            </div>
          </details>
        )}
        {!!params.size && (
          <Button size="sm" variant="ghost" onClick={() => update(new URLSearchParams())}>
            Reset
          </Button>
        )}
      </div>
      {events.isError ? (
        <p className="p-5 text-sm text-destructive" role="alert">
          {events.error.message}
        </p>
      ) : events.isLoading ? (
        <p className="p-5 text-sm">Loading events…</p>
      ) : (
        <>
          {events.data?.items.length ? (
            <ol className="p-5">
              {events.data.items.map((e) => (
                <Entry key={e.seq} event={e} compact={!!id} />
              ))}
            </ol>
          ) : (
            <p className="p-6 text-sm text-muted-foreground">No recorded events match this view.</p>
          )}
          {events.data && (!id || events.data.next || params.has('cursor')) && (
            <Paging data={events.data} set={set} limit={id ? undefined : params.get('limit') || '25'} />
          )}
        </>
      )}
    </section>
  );
}
export function LogsPage() {
  return (
    <div className="grid gap-5">
      <div>
        <h1 className="text-2xl">Event log</h1>
        <p className="mt-1 text-sm text-muted-foreground">Flow history, program traces, step attempts and output, newest first.</p>
      </div>
      <Timeline />
    </div>
  );
}

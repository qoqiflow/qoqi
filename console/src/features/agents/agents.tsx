import { ArrowLeft, ArrowUpRight, Bot, ChevronRight, CornerDownRight, Wrench } from 'lucide-react';
import { Link, useParams, useSearchParams } from 'react-router-dom';
import { changeQuery, dateBounds, Dates, Paging, SearchInput } from '@/components/paging';
import { ChoiceSelect } from '@/components/ui/select';
import { useAgents } from '@/lib/queries';
import { clock, span } from '@/lib/time';
import type { AgentTurn } from '@/lib/types';
import { cn } from '@/lib/utils';

const count = (value: number) => value.toLocaleString();
const usd = (value: number) => '$' + (value / 1_000_000).toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 6 });

function Outcome({ status }: { status: string }) {
  return (
    <span className={cn('inline-flex max-w-full items-center gap-1.5 rounded-full px-2.5 py-1 text-xs font-semibold',
      status === 'done' ? 'bg-success/10 text-success' : status === 'running' ? 'bg-primary/10 text-primary' : 'bg-destructive/10 text-destructive')}>
      <span className="size-1.5 shrink-0 rounded-full bg-current" />
      <span className="truncate capitalize">{status}</span>
    </span>
  );
}

function Sessions({ items }: { items: AgentTurn[] }) {
  return (
    <div className="overflow-x-auto">
      <table className="w-full text-left text-sm whitespace-nowrap tabular-nums">
        <thead className="border-y bg-muted/40 text-xs text-muted-foreground">
          <tr>{['Session', 'Outcome', 'Model', 'Turns', 'Tools', 'Tokens', 'Est. cost', 'Elapsed', 'Updated', ''].map(label =>
            <th key={label} className="px-4 py-3 font-medium">{label}</th>)}</tr>
        </thead>
        <tbody className="divide-y">
          {items.map(a => (
            <tr key={a.key} className="relative transition-colors hover:bg-muted/40 focus-within:bg-muted/40">
              <td className="max-w-64 px-4 py-3">
                <Link className="block truncate font-semibold after:absolute after:inset-0" to={'/agents/' + a.key}>
                  {a.id || 'Program'}
                  <span className="mt-0.5 block truncate font-mono text-xs font-normal text-muted-foreground">{a.sessionId}</span>
                </Link>
              </td>
              <td className="max-w-48 px-4"><Outcome status={a.status} /></td>
              <td className="max-w-52 truncate px-4">{a.turn.model || 'Unknown'}</td>
              <td className="px-4">{count(a.index)}</td>
              <td className="px-4">{count(a.calls)}</td>
              <td className="px-4">{count(a.tokens)}</td>
              <td className="px-4">{a.costMicros == null ? '—' : usd(a.costMicros)}</td>
              <td className="px-4">{span(a.elapsedMs)}</td>
              <td className="px-4 text-xs text-muted-foreground">{clock(a.at)}</td>
              <td className="pr-4"><ChevronRight className="size-4 text-muted-foreground" /></td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function Budget({ label, value, limit, format = count }: {
  label: string; value: number | null; limit: number; format?: (n: number) => string;
}) {
  const used = limit > 0 && value != null ? Math.round(value / limit * 100) : null;
  return (
    <div className="grid gap-2">
      <div className="flex justify-between gap-2 text-xs">
        <span className="font-medium">{label}</span>
        <span className="text-muted-foreground tabular-nums">
          {value == null ? 'No pricing' : format(value)}{limit > 0 && ' / ' + format(limit)}
        </span>
      </div>
      {used != null && (
        <div className="h-1.5 overflow-hidden rounded-full bg-muted" role="meter" aria-label={label} aria-valuenow={Math.max(0, Math.min(used, 100))} aria-valuetext={used + '%'}>
          <div className={cn('h-full rounded-full', used >= 100 ? 'bg-destructive' : 'bg-primary')} style={{ width: Math.max(0, Math.min(100, used)) + '%' }} />
        </div>
      )}
    </div>
  );
}

export function Summary({ agent: a }: { agent: AgentTurn }) {
  const log: Record<string, string> = a.id ? { instance: a.id, birth: a.birth, source: 'flow' } : { session: a.birth.replace(/^program:/, ''), source: 'program' };
  const limits = a.limits;
  return (
    <aside className="surface h-fit min-w-0 space-y-5 p-5 lg:sticky lg:top-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className="text-base">Session</h2><Outcome status={a.status} />
      </div>
      <p className="break-all font-mono text-xs text-muted-foreground">{a.sessionId}</p>
      <div className="space-y-4 border-y py-5">
        <h3 className="text-sm">Budget usage</h3>
        <Budget label="Turns" value={a.index} limit={limits.turns} />
        <Budget label="Tool calls" value={a.calls} limit={limits.calls} />
        <Budget label="Tokens" value={a.tokens} limit={limits.totalTokens} />
        <Budget label="Output tokens" value={a.outputTokens} limit={limits.outputTokens} />
        <Budget label="Elapsed" value={a.elapsedMs} limit={limits.elapsedMs} format={span} />
        <Budget label="Est. cost" value={a.costMicros} limit={limits.costMicros} format={usd} />
      </div>
      <div className="grid gap-3 text-sm font-medium text-primary">
        {a.id && <Link className="flex items-center gap-1" to={'/instances/' + encodeURIComponent(a.id)}>View execution <ArrowUpRight className="size-4" /></Link>}
        <Link className="flex items-center gap-1" to={'/logs?' + new URLSearchParams({ ...log, kind: 'trace' })}>View traces <ArrowUpRight className="size-4" /></Link>
      </div>
    </aside>
  );
}

export function Turn({ item: a }: { item: AgentTurn }) {
  const { turn: t } = a;
  return (
    <article className="min-w-0 space-y-4 p-5 text-sm [overflow-wrap:anywhere]">
      <header className="flex flex-wrap items-center gap-3">
        <h3 className="font-semibold">Turn {a.index}</h3>
        <time className="text-xs text-muted-foreground">{clock(a.at)}</time>
        <span className="ml-auto text-xs text-muted-foreground">{count(t.usage.input)} in · {count(t.usage.output)} out
          {t.usage.cacheRead + t.usage.cacheWrite > 0 && ' · ' + count(t.usage.cacheRead + t.usage.cacheWrite) + ' cached'}
        </span>
      </header>
      {a.prompt && <div className="ml-auto w-fit max-w-[90%] rounded-xl rounded-tr-sm bg-primary/10 px-4 py-3 whitespace-pre-wrap">{a.prompt}</div>}
      <div className="grid grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-2">
        <Bot className="size-5 text-primary" /><strong>{t.model || 'Model'}</strong>
        <span className="font-mono text-xs text-muted-foreground">{span(t.modelMs)}</span>
      </div>
      {a.answer && <p className="ml-7 whitespace-pre-wrap">{a.answer}</p>}
      {t.calls?.map((call, i) => (
        <div key={i} className="ml-1 flex items-start gap-2">
          <CornerDownRight className="mt-2 size-4 shrink-0 text-muted-foreground" />
          <details className="min-w-0 flex-1 rounded-lg border bg-muted/20">
            <summary className="flex cursor-pointer flex-wrap items-center gap-2 px-3 py-2 text-xs">
              <Wrench className="size-3.5" /><code>{call.name}</code>
              <span className={call.failed ? 'text-destructive' : 'text-success'}>{call.failed ? 'Failed' : 'Succeeded'}</span>
              <span className="ml-auto font-mono text-muted-foreground">{span(call.durationMs)}</span>
            </summary>
            <div className="grid gap-2 border-t p-3 text-xs whitespace-pre-wrap">
              {call.input && <><strong>Arguments</strong><code>{call.input}</code></>}
              {call.output && <><strong>Result</strong><code>{call.output}</code></>}
              {!call.input && !call.output && 'Tool content was not recorded.'}
            </div>
          </details>
        </div>
      ))}
      {!a.prompt && !a.answer && !t.calls?.length && <p className="ml-7 text-xs text-muted-foreground">Message content unavailable.</p>}
    </article>
  );
}

export function AgentsPage() {
  const { key } = useParams();
  const [params, update] = useSearchParams();
  const set = (name: string, value: string) => update(changeQuery(params, name, value));
  const query = dateBounds(params);
  if (key) query.set('key', key);
  const { data, isError } = useAgents(query);
  const summary = useAgents(new URLSearchParams({ summary: key || '' }), !!key);
  const latest = summary.data?.items[0] ?? data?.items.at(-1);
  return (
    <div className="grid min-w-0 gap-5">
      {key && <Link className="flex w-fit items-center gap-1 text-sm text-muted-foreground hover:text-foreground" to="/agents"><ArrowLeft className="size-4" /> All sessions</Link>}
      <header>
        <h1 className="break-all text-2xl">{key ? latest?.id || 'Program session' : 'Agents'}</h1>
        <p className="mt-1 text-sm text-muted-foreground">{key ? 'Conversation and calls in execution order.' : 'Sessions recorded by std.agent across flows and programs.'}</p>
      </header>
      <div className={cn('grid min-w-0 gap-5', key && 'lg:grid-cols-[minmax(0,1fr)_19rem]')}>
        <section className="surface min-w-0 self-start overflow-hidden">
          {!key && (
            <div className="flex flex-wrap items-end gap-3 p-4">
              <SearchInput value={params.get('q') ?? ''} onChange={v => set('q', v)} placeholder="Model, session or execution" />
              <ChoiceSelect label="Source" value={params.get('source') ?? ''} onChange={v => set('source', v)}
                options={[{ value: '', label: 'All sources' }, { value: 'flow', label: 'Flows' }, { value: 'program', label: 'Programs' }]} />
              <ChoiceSelect label="Outcome" value={params.get('status') ?? ''} onChange={v => set('status', v)}
                options={[{ value: '', label: 'All outcomes' }, { value: 'running', label: 'Running' }, { value: 'done', label: 'Done' }, { value: 'stopped', label: 'Stopped' }]} />
              <Dates params={params} set={set} />
            </div>
          )}
          {isError ? <p className="p-5 text-sm text-destructive" role="alert">Could not load agent traces. Check the filters and try again.</p>
            : !data ? <p className="p-5 text-sm">Loading sessions…</p>
            : !data.items.length ? (
              <div className="grid justify-items-center gap-3 border-t px-4 py-14 text-center">
                <Bot className="size-9 text-muted-foreground" />
                <h2>{key ? 'No turns found' : 'No matching sessions'}</h2>
                <p className="max-w-md text-sm text-muted-foreground">Enable tracing on an agent session. In a standalone program, wrap the call in <code>trace.withConsole</code>.</p>
              </div>
            ) : key ? <div className="divide-y">{data.items.map(a => <Turn key={a.index} item={a} />)}</div> : <Sessions items={data.items} />}
          {data && <Paging data={data} limit={params.get('limit') ?? '25'} set={set} />}
        </section>
        {key && latest && <Summary agent={latest} />}
      </div>
    </div>
  );
}

import { ChoiceSelect } from '@/components/ui/select';
import { useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import {
  ArrowDown,
  ArrowRight,
  ArrowUp,
  ArrowUpDown,
  Bookmark,
  Check,
  ChevronRight,
  Columns3,
  Copy,
  ExternalLink,
  Filter,
  Inbox,
  Link2,
  RefreshCw,
  Trash2,
} from 'lucide-react';
import { toast } from 'sonner';
import { useAuth } from '@/auth/auth';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { Sheet, SheetContent, SheetTitle, SheetDescription } from '@/components/ui/sheet';
import { Skeleton } from '@/components/ui/skeleton';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { StatusBadge, StatusDot } from '@/components/status';
import { Dates, Paging, SearchInput } from '@/components/paging';
import { Timeline } from '@/features/logs/logs';
import { changeRunFilter, runSearch } from '@/lib/run-search';
import { doing } from '@/lib/describe';
import { useCounts, useInstance, useProgram, useRuns } from '@/lib/queries';
import { clock, relative, span, useNow } from '@/lib/time';
import { statuses, type Run } from '@/lib/types';
import { cn, shortName } from '@/lib/utils';

const labels = {
  instance: 'Execution',
  flow: 'Flow',
  status: 'Status',
  stage: 'Stage',
  started: 'Started',
  updated: 'Last update',
  duration: 'Duration',
  steps: 'Steps',
  retries: 'Retries',
  version: 'Version',
  parent: 'Parent',
};
const defaults = ['instance', 'flow', 'status', 'stage', 'started', 'duration', 'retries'];
const sortable = ['instance', 'started', 'updated', 'duration', 'steps', 'retries'];
const urlOf = (id: string) => '/instances/' + encodeURIComponent(id);

async function copy(value: string) {
  try {
    await navigator.clipboard.writeText(value);
    toast.success('Copied to clipboard');
  } catch {
    toast.error('Clipboard access unavailable');
  }
}

export function InstancesPage() {
  return (
    <div className="grid gap-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-2xl">Executions</h1>
        <Button variant="outline" onClick={() => copy(location.href)}>
          <Link2 /> Copy view link
        </Button>
      </div>
      <InstanceList />
    </div>
  );
}

function SavedViews({ params, apply }: { params: URLSearchParams; apply: (query: string) => void }) {
  const { prefs, setPrefs } = useAuth();
  const views = prefs.runViews ?? [];
  const [name, setName] = useState('');
  const [open, setOpen] = useState(false);
  const current = new URLSearchParams(params);
  current.delete('cursor');
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button variant="outline">
          <Bookmark /> Views
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="grid gap-3">
        <h3 className="text-sm font-semibold">Saved views</h3>
        {views.map((v) => (
          <div key={v.name} className="flex min-w-0 items-center gap-1">
            <button
              className="min-w-0 flex-1 cursor-pointer truncate text-left text-sm hover:text-primary"
              onClick={() => {
                apply(v.query);
                setOpen(false);
              }}
            >
              {v.name}
            </button>
            <Button
              variant="ghost"
              size="icon"
              aria-label={'Remove ' + v.name}
              onClick={() => setPrefs({ runViews: views.filter((x) => x.name !== v.name) })}
            >
              <Trash2 />
            </Button>
          </div>
        ))}
        <form
          className="flex gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            if (!name.trim()) return;
            setPrefs({ runViews: [...views, { name: name.trim(), query: current.toString() }] });
            setName('');
            setOpen(false);
          }}
        >
          <Input placeholder="View name" aria-label="View name" maxLength={35} value={name} onChange={(e) => setName(e.target.value)} />
          <Button
            disabled={!name.trim() || views.some((v) => v.name === name.trim()) || views.length >= 12 || current.toString().length > 950}
          >
            Save
          </Button>
        </form>
      </PopoverContent>
    </Popover>
  );
}

export function InstanceList({ only }: { only?: string }) {
  const [params, setParams] = useSearchParams();
  const { prefs, setPrefs } = useAuth();
  const [expanded, expand] = useState(false);
  const [paused, pause] = useState(false);
  const program = useProgram();
  const { all, byFlow } = useCounts();
  const columns = prefs.runColumns ?? defaults;
  const [anchor] = useState(Date.now);
  const query = runSearch(params, anchor);
  const flow = only ?? query.get('flow') ?? '';
  const counts = flow ? byFlow.get(flow) : all;
  const active = (query.get('status') ?? '').split(',').filter(Boolean);
  if (only) query.set('flow', only);
  const page = useRuns(query, true, !paused && !params.has('cursor'));
  const set = (key: string, value: string) => setParams(changeRunFilter(params, key, value), { replace: true });
  const advanced = ['from', 'to', 'stage', 'version', 'parent', 'minRetries', 'minDuration', 'instance', 'field'];
  const filters = advanced.filter((k) => params.has(k));
  const sort = params.get('sort') || '-started';
  return (
    <div className="grid min-w-0 grid-cols-1 gap-4">
      <div className="flex flex-wrap items-center gap-1.5">
        <button className="filter-pill" aria-pressed={!active.length} onClick={() => set('status', '')}>
          All <span>{Object.values(counts ?? {}).reduce((a, b) => a + b, 0)}</span>
        </button>
        {statuses.map((s) => (
          <button
            key={s}
            className="filter-pill"
            aria-pressed={active.includes(s)}
            onClick={() => set('status', (active.includes(s) ? active.filter((v) => v !== s) : [...active, s]).join(','))}
          >
            <StatusDot status={s} />
            {s}
            <span>{counts?.[s] ?? 0}</span>
          </button>
        ))}
      </div>
      <div className="surface overflow-hidden">
        <div className="flex flex-wrap items-center gap-2 p-3.5 [&>div:first-child]:max-sm:basis-full">
          <SearchInput placeholder="Search ID, flow or indexed input" value={params.get('q') ?? ''} onChange={(s) => set('q', s)} />
          {!only && (
            <ChoiceSelect
              label="Flow"
              className="max-w-56"
              value={flow}
              onChange={(v) => set('flow', v)}
              options={[
                { value: '', label: 'All flows' },
                ...[...new Set([...(program.data?.flows ?? []).map((f) => f.name), ...byFlow.keys()])]
                  .sort().map((name) => ({ value: name, label: name })),
              ]}
            />
          )}
          <Button variant={expanded ? 'secondary' : 'outline'} aria-expanded={expanded} onClick={() => expand(!expanded)}>
            <Filter />
            Filters{filters.length > 0 && ' · ' + filters.length}
          </Button>
          <Button
            variant={query.has('inbox') ? 'default' : 'outline'}
            aria-pressed={query.has('inbox')}
            onClick={() => set('inbox', query.has('inbox') ? '' : '1')}
          >
            <Inbox />
            Inbox
          </Button>
          {!only && <SavedViews params={params} apply={(query) => setParams(query)} />}
          <Popover>
            <PopoverTrigger asChild>
              <Button className="hidden sm:inline-flex" variant="outline" size="icon" aria-label="Choose columns">
                <Columns3 />
              </Button>
            </PopoverTrigger>
            <PopoverContent align="end" className="grid w-52 gap-1">
              <span className="mb-1 text-xs font-semibold text-muted-foreground">Visible columns</span>
              {Object.entries(labels)
                .slice(1)
                .map(([k, label]) => (
                  <label key={k} className="flex cursor-pointer items-center gap-2 rounded-md p-1 text-sm hover:bg-accent">
                    <input
                      type="checkbox"
                      checked={columns.includes(k)}
                      onChange={() => setPrefs({ runColumns: columns.includes(k) ? columns.filter((c) => c !== k) : [...columns, k] })}
                    />
                    {label}
                  </label>
                ))}
              <Button variant="ghost" size="sm" onClick={() => setPrefs({ runColumns: defaults })}>
                Reset columns
              </Button>
            </PopoverContent>
          </Popover>
          <Button variant="ghost" disabled={params.has('cursor')} onClick={() => pause(!paused)}>
            {paused ? 'Resume' : 'Pause'}
          </Button>
          <Button variant="ghost" size="icon" aria-label="Refresh executions" onClick={() => page.refetch()}>
            <RefreshCw className={cn(page.isFetching && 'animate-spin')} />
          </Button>
        </div>
        {expanded && (
          <div className="grid gap-3 border-t bg-muted/30 p-4 sm:grid-cols-2 xl:grid-cols-4">
            <p className="col-span-full text-xs text-muted-foreground">
              Search examples <code className="ml-2 break-words text-foreground">flow:Expense status:waiting after:24h</code> ·{' '}
              <code className="text-foreground">retries:&gt;2</code> · <code className="text-foreground">field:author=lin</code>
            </p>
            <Dates params={params} set={set} />
            {(
              [
                ['stage', 'Stage'],
                ['version', 'Version prefix'],
                ['parent', 'Parent ID'],
                ['instance', 'Exact ID'],
                ['field', 'Input field (name=value)'],
                ['minRetries', 'Minimum retries'],
                ['minDuration', 'Minimum duration (ms)'],
              ] as const
            ).map(([key, label]) => (
              <label key={key} className="grid min-w-0 gap-1 text-xs font-semibold text-muted-foreground">
                {label}
                <Input
                  className="bg-card font-normal text-foreground"
                  type={key.startsWith('min') ? 'number' : 'text'}
                  min="0"
                  value={query.get(key) ?? ''}
                  onChange={(e) => set(key, e.target.value)}
                />
              </label>
            ))}
          </div>
        )}
        {params.size > 0 && (
          <div className="flex flex-wrap items-center gap-2 px-4 pb-3 text-xs">
            {filters.map((k) => (
              <button key={k} className="filter-pill normal-case!" onClick={() => set(k, '')}>
                {k} = {params.get(k)} ×
              </button>
            ))}
            <Button variant="ghost" size="sm" onClick={() => setParams({})}>
              Reset view
            </Button>
          </div>
        )}
        {page.isLoading ? (
          <Skeleton className="m-4 h-48" />
        ) : page.isError ? (
          <p role="alert" className="p-6 text-sm text-destructive">
            {page.error.message}
          </p>
        ) : (
          page.data && (
            <>
              <RunTable items={page.data.items} columns={columns} sort={sort} onSort={(s) => set('sort', s)} />
              <Paging data={page.data} limit={params.get('limit') || '25'} set={set} />
            </>
          )
        )}
      </div>
    </div>
  );
}

export function RunTable({
  items,
  columns,
  sort,
  onSort,
}: {
  items: Run[];
  columns: string[];
  sort?: string;
  onSort?: (v: string) => void;
}) {
  const [selected, select] = useState<Run>();
  const [checked, check] = useState<string[]>([]);
  const picked = items.filter((v) => checked.includes(v.id));
  const now = useNow(5000);
  const visible = (Object.keys(labels) as (keyof typeof labels)[]).filter((k) => k === 'instance' || columns.includes(k));
  const allSelected = items.length > 0 && picked.length === items.length;
  if (!items.length)
    return (
      <div className="grid justify-items-center gap-2 border-t px-4 py-12 text-sm text-muted-foreground">
        <Inbox className="mb-1 size-7" />
        <strong>No executions found</strong>Try a different view or start a flow.
      </div>
    );
  return (
    <>
      {picked.length > 0 && (
        <div className="flex flex-wrap items-center gap-2 border-t bg-primary/5 px-4 py-2 text-sm">
          <span className="mr-auto">{picked.length} selected</span>
          <Button size="sm" variant="outline" onClick={() => copy(picked.map((i) => i.id).join('\n'))}>
            <Copy />
            Copy IDs
          </Button>
          <Button size="sm" variant="outline" onClick={() => copy(picked.map((i) => location.origin + urlOf(i.id)).join('\n'))}>
            <Link2 />
            Copy links
          </Button>
          <Button size="sm" variant="ghost" onClick={() => check([])}>
            <Check />
            Clear
          </Button>
        </div>
      )}
      <div className="sm:hidden">
        {onSort && (
          <div className="flex items-center justify-between gap-2 border-t px-3 py-2 text-xs">
            <label className="flex items-center gap-2">
              <input type="checkbox" checked={allSelected} onChange={() => check(allSelected ? [] : items.map((v) => v.id))} />
              Select page
            </label>
            <ChoiceSelect
              label="Sort executions"
              value={sort ?? '-started'}
              onChange={onSort}
              options={sortable.flatMap((key) =>
                ['-', ''].map((prefix) => ({
                  value: prefix + key,
                  label: labels[key as keyof typeof labels] + (prefix ? ' ↓' : ' ↑'),
                })),
              )}
            />
          </div>
        )}
        {items.map((v) => (
          <div key={v.program + v.id} className="flex items-center gap-3 border-t px-3 py-3.5">
            {onSort && (
              <input
                type="checkbox"
                aria-label={'Select ' + v.id}
                checked={checked.includes(v.id)}
                onChange={(e) => check(e.target.checked ? [...checked, v.id] : checked.filter((id) => id !== v.id))}
              />
            )}
            <button className="grid min-w-0 flex-1 gap-1.5 text-left" onClick={() => select(v)}>
              <span className="flex min-w-0 items-center justify-between gap-2">
                <span className="truncate font-mono text-[13px] font-semibold">{v.id}</span>
                <StatusBadge status={v.status} aside={!!v.aside} />
              </span>
              <span className="truncate text-xs text-muted-foreground">
                {shortName(v.flow)} · {relative(v.started, now)}
                {v.stage ? ' · ' + v.stage : ''}
              </span>
            </button>
          </div>
        ))}
      </div>
      <div className="hidden sm:block">
        <Table>
          <TableHeader>
            <TableRow className="border-t">
              {onSort && (
                <TableHead className="w-9 pl-4">
                  <input
                    type="checkbox"
                    aria-label="Select page"
                    checked={allSelected}
                    onChange={() => check(allSelected ? [] : items.map((v) => v.id))}
                  />
                </TableHead>
              )}
              {visible.map((k) => {
                const current = sort?.replace(/^-/, '') === k;
                const Icon = current ? (sort?.startsWith('-') ? ArrowDown : ArrowUp) : ArrowUpDown;
                return (
                  <TableHead
                    key={k}
                    className="first:pl-5"
                    aria-sort={current ? (sort?.startsWith('-') ? 'descending' : 'ascending') : undefined}
                  >
                    {onSort && sortable.includes(k) ? (
                      <button
                        className="flex cursor-pointer items-center gap-1.5 hover:text-primary"
                        onClick={() => onSort(sort === '-' + k ? k : '-' + k)}
                      >
                        {labels[k]}
                        <Icon className={cn('size-3.5', current ? 'text-primary' : 'opacity-60')} />
                      </button>
                    ) : (
                      labels[k]
                    )}
                  </TableHead>
                );
              })}
              <TableHead className="w-9">
                <span className="sr-only">Preview</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {items.map((v) => {
              const cells = {
                instance: (
                  <Link
                    className="block max-w-56 truncate font-mono text-[13px] font-medium hover:text-primary hover:underline"
                    title={v.id}
                    to={urlOf(v.id)}
                  >
                    {v.id}
                  </Link>
                ),
                flow: (
                  <Link className="block max-w-44 truncate hover:text-primary" title={v.flow} to={'/flows/' + encodeURIComponent(v.flow)}>
                    {shortName(v.flow)}
                  </Link>
                ),
                status: <StatusBadge status={v.status} aside={!!v.aside} />,
                stage: (
                  <span className="block max-w-40 truncate" title={v.stage}>
                    {v.stage || '—'}
                  </span>
                ),
                started: <time title={new Date(v.started).toLocaleString()}>{relative(v.started, now)}</time>,
                updated: clock(v.updated),
                duration: span(['done', 'failed'].includes(v.status) ? v.duration : now - v.started),
                steps: v.stepCount,
                retries: v.retries,
                version: v.version?.replace(/^sha256:/, '').slice(0, 8) || '—',
                parent: v.parent || '—',
              };
              return (
                <TableRow
                  key={v.program + ':' + v.id}
                  className="group cursor-pointer hover:bg-primary/4"
                  onClick={(e) => {
                    if (!(e.target as HTMLElement).closest('a,button,input,label')) select(v);
                  }}
                >
                  {onSort && (
                    <TableCell className="pl-4">
                      <input
                        aria-label={'Select ' + v.id}
                        type="checkbox"
                        checked={checked.includes(v.id)}
                        onChange={(e) => check(e.target.checked ? [...checked, v.id] : checked.filter((id) => id !== v.id))}
                      />
                    </TableCell>
                  )}
                  {visible.map((k) => (
                    <TableCell key={k} className={cn('first:pl-5 text-[13px]', k !== 'instance' && 'text-muted-foreground')}>
                      {cells[k]}
                    </TableCell>
                  ))}
                  <TableCell className="pr-3">
                    <button
                      className="grid size-7 cursor-pointer place-items-center rounded-md text-muted-foreground group-hover:bg-accent group-hover:text-primary"
                      aria-label={'Preview ' + v.id}
                      onClick={() => select(v)}
                    >
                      <ChevronRight className="size-4" />
                    </button>
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      </div>
      <Sheet
        open={!!selected}
        onOpenChange={(open) => {
          if (!open) select(undefined);
        }}
      >
        <SheetContent className="w-full overflow-y-auto p-5 sm:max-w-xl">{selected && <Preview run={selected} />}</SheetContent>
      </Sheet>
    </>
  );
}

function Preview({ run }: { run: Run }) {
  const detail = useInstance(run.id);
  const now = useNow();
  return (
    <>
      <SheetTitle className="mr-6 break-all font-mono">{run.id}</SheetTitle>
      <SheetDescription>
        {shortName(run.flow)} · {clock(run.started)}
      </SheetDescription>
      <div className="flex items-center justify-between gap-2">
        <StatusBadge status={detail.data?.status ?? run.status} />
        <Button asChild variant="outline" size="sm">
          <Link to={urlOf(run.id)}>
            Full details <ExternalLink />
          </Link>
        </Button>
      </div>
      <p className="text-sm break-words">{detail.data ? doing(detail.data, now).text : detail.error?.message}</p>
      <h3 className="flex items-center gap-2 text-sm font-semibold">
        <ArrowRight className="size-4 text-primary" />
        Timeline
      </h3>
      <div>
        <Timeline id={run.id} birth={run.birth} />
      </div>
    </>
  );
}

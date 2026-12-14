import { ChoiceSelect } from '@/components/ui/select';
import { useState } from 'react';
import { Link } from 'react-router-dom';
import {
  Activity,
  ArrowRight,
  CheckCircle2,
  ChevronRight,
  CircleAlert,
  Clock3,
  Code2,
  GitBranch,
  Inbox,
  Layers3,
  PauseCircle,
  RotateCw,
  Workflow,
} from 'lucide-react';
import { useAuth } from '@/auth/auth';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { RunTable } from '@/features/instances/instances';
import { useCounts, useProgram, useRuns, useStats } from '@/lib/queries';
import { cn } from '@/lib/utils';
import type { DayStats } from '@/lib/types';

export function OverviewPage() {
  const { me } = useAuth();
  const program = useProgram();
  const { all, inbox, error, loading } = useCounts();
  const total = Object.values(all).reduce((s, n) => s + n, 0);
  const latest = useRuns(new URLSearchParams({ limit: '6', sort: '-updated' }));
  const retried = useRuns(new URLSearchParams({ limit: '1', minRetries: '1' }));
  const cards = [
    { label: 'Total executions', icon: Layers3, n: total, to: '', tone: 'text-primary bg-primary/10' },
    { label: 'Running', icon: Activity, n: all.running, to: '?status=running', tone: 'text-info bg-info/10' },
    { label: 'Waiting', icon: Clock3, n: all.waiting, to: '?status=waiting', tone: 'text-warning bg-warning/10' },
    { label: 'Completed', icon: CheckCircle2, n: all.done, to: '?status=done', tone: 'text-success bg-success/10' },
  ];
  const queue = [
    {
      label: 'Stopped',
      hint: 'Review and resume',
      n: all.stopped,
      to: 'status=stopped',
      icon: PauseCircle,
      tone: 'text-orange-600 dark:text-orange-300',
    },
    { label: 'Awaiting a message', hint: 'Waiting on an inbox', n: inbox, to: 'inbox=1', icon: Inbox, tone: 'text-primary' },
    { label: 'Failed', hint: 'Includes cancellations', n: all.failed, to: 'status=failed', icon: CircleAlert, tone: 'text-destructive' },
    {
      label: 'Retried',
      hint: 'At least one retry',
      n: retried.data?.total,
      to: 'minRetries=1&sort=-retries',
      icon: RotateCw,
      tone: 'text-muted-foreground',
    },
  ];
  return (
    <div className="grid gap-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-2xl">Overview</h1>
        <div className="flex items-center gap-4 text-sm font-medium">
          <Link className="flex items-center gap-2 text-muted-foreground hover:text-primary" to="/flows">
            <Workflow className="size-4" />
            {program.data?.flows.length ?? 0} flows
          </Link>
          <Button variant="outline" asChild>
            <Link to="/deployments">
              <GitBranch />
              Deployments
            </Link>
          </Button>
        </div>
      </div>
      {error && (
        <p className="text-destructive" role="alert">
          {error.message}
        </p>
      )}
      {!program.isLoading && !program.data?.flows.length && (
        <section className="surface flex flex-wrap items-center justify-between gap-5 p-6">
          <div>
            <h2 className="mb-2 text-lg font-semibold">Deploy your first flow</h2>
            <code className="text-sm text-muted-foreground">qoqi deploy shop.qi</code>
          </div>
          {!me.operator && (
            <Button asChild>
              <Link to="/editor?new=1">
                <Code2 />
                Open editor
              </Link>
            </Button>
          )}
        </section>
      )}
      <section className="grid grid-cols-2 gap-3 xl:grid-cols-4 xl:gap-4" aria-label="Current state">
        {cards.map(({ label, icon: Icon, n, to, tone }) => (
          <Link
            key={label}
            to={'/instances' + to}
            className="surface group grid gap-3 p-4 transition-colors hover:border-primary/50 xl:p-5"
          >
            <div className="flex items-center justify-between gap-2 text-[13px] font-semibold text-muted-foreground">
              <span>{label}</span>
              <span className={cn('grid size-8 shrink-0 place-items-center rounded-lg', tone)}>
                <Icon className="size-[17px]" />
              </span>
            </div>
            <div className="flex items-center justify-between text-3xl font-bold tracking-tight">
              {loading || error ? '—' : n.toLocaleString()}
              <ArrowRight className="size-4 text-muted-foreground/60 transition-transform group-hover:translate-x-1 group-hover:text-primary" />
            </div>
          </Link>
        ))}
      </section>
      <div className="grid gap-4 xl:grid-cols-[minmax(0,1.85fr)_minmax(20rem,1fr)]">
        <Volume />
        <section className="surface flex flex-col px-5 py-4">
          <h2 className="mb-2 text-base font-bold">Review queue</h2>
          <div className="grid flex-1 divide-y">
            {queue.map(({ label, hint, n, to, icon: Icon, tone }) => (
              <Link key={label} to={'/instances?' + to} className="group flex items-center gap-3 py-2.5 hover:text-primary">
                <Icon className={cn('size-[18px] shrink-0', tone)} />
                <div className="grid min-w-0 flex-1 gap-0.5">
                  <span className="text-[13px] font-semibold">{label}</span>
                  <span className="text-xs text-muted-foreground">{hint}</span>
                </div>
                <strong>{loading || error ? '—' : (n?.toLocaleString() ?? '—')}</strong>
                <ChevronRight className="size-4 text-muted-foreground/60 group-hover:text-primary" />
              </Link>
            ))}
          </div>
        </section>
      </div>
      <section className="surface overflow-hidden">
        <div className="flex flex-wrap items-center justify-between gap-2 px-5 py-4">
          <h2 className="text-base font-bold">Recent executions</h2>
          <Link to="/instances?sort=-updated" className="flex items-center gap-1.5 text-[13px] font-semibold text-primary hover:underline">
            View all <ArrowRight className="size-4" />
          </Link>
        </div>
        {latest.isError ? (
          <p className="p-5 text-destructive">{latest.error.message}</p>
        ) : latest.data ? (
          <RunTable items={latest.data.items} columns={['instance', 'flow', 'status', 'steps', 'duration', 'updated']} />
        ) : (
          <Skeleton className="h-48" />
        )}
      </section>
    </div>
  );
}

function Volume() {
  const [period, setPeriod] = useState(14);
  const stats = useStats(period);
  const days = stats.data?.days ?? [];
  const total = days.reduce((n, d) => n + d.started, 0);
  const [picked, pick] = useState<DayStats>();
  const max = Math.max(1, ...days.map((d) => d.started));
  const tick = Math.ceil(max / 4);
  const date = (s: string) => new Date(s + 'T00:00:00').toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
  return (
    <section className="surface flex flex-col gap-3 p-5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-base font-bold">Execution volume</h2>
        <ChoiceSelect
          label="Activity period"
          value={String(period)}
          onChange={(v) => {
            setPeriod(Number(v));
            pick(undefined);
          }}
          options={[7, 14, 30].map((n) => ({ value: String(n), label: 'Last ' + n + ' days' }))}
        />
      </div>
      <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
        <span>
          <strong className="mr-1 font-bold text-foreground">
            {picked ? date(picked.day) + ' · ' : ''}
            {(picked?.started ?? total).toLocaleString()}
          </strong>{' '}
          started
        </span>
        <Link to="/activity" className="flex items-center gap-1 font-semibold text-primary hover:underline">
          Analytics <ArrowRight className="size-3.5" />
        </Link>
      </div>
      {stats.isError ? (
        <p role="alert" className="text-sm text-destructive">
          Activity unavailable
        </p>
      ) : stats.isLoading ? (
        <Skeleton className="h-44" />
      ) : (
        <div className="relative mt-2 mb-6 ml-9 min-h-40 flex-1">
          {[0, 1, 2, 3, 4].map((i) => (
            <div key={i} className="pointer-events-none absolute right-0 left-0 border-t border-dashed" style={{ bottom: i * 25 + '%' }}>
              <span className="absolute right-[calc(100%+8px)] -translate-y-1/2 text-[11px] text-muted-foreground">
                {Intl.NumberFormat('en', { notation: 'compact' }).format(i * tick)}
              </span>
            </div>
          ))}
          <div className="absolute inset-0 flex items-stretch">
            {days.map((d, i) => (
              <Link
                to={'/instances?from=' + d.day + '&to=' + d.day}
                key={d.day}
                className="group relative flex min-w-0 flex-1 items-end justify-center rounded-t hover:bg-primary/5"
                onFocus={() => pick(d)}
                onBlur={() => pick(undefined)}
                onMouseEnter={() => pick(d)}
                onMouseLeave={() => pick(undefined)}
                aria-label={d.day + ' · ' + d.started + ' started'}
              >
                <span
                  className={cn('w-[68%] max-w-9 rounded-t bg-primary/80 group-hover:bg-primary', !d.started && 'bg-primary/15')}
                  style={{ height: d.started ? Math.max(2, (100 * d.started) / (tick * 4)) + '%' : '2px' }}
                />
                {(i === 0 || i === days.length - 1 || i === Math.floor(days.length / 2) || (period === 14 && (i === 3 || i === 10))) && (
                  <span
                    className={cn(
                      'absolute top-full mt-2 text-[11px] whitespace-nowrap text-muted-foreground',
                      i === 0 && 'left-0',
                      i === days.length - 1 && 'right-0',
                      period === 14 && (i === 3 || i === 10) && 'hidden sm:block',
                    )}
                  >
                    {date(d.day)}
                  </span>
                )}
              </Link>
            ))}
          </div>
        </div>
      )}
    </section>
  );
}

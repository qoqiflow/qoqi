import { useState } from 'react';
import { Gauge } from 'lucide-react';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Skeleton } from '@/components/ui/skeleton';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { useMeasures } from '@/lib/queries';
import type { MeasureStats } from '@/lib/types';
import { StatTile } from '@/features/activity/charts';

// What the steps traced with trace.measure: the tokens a model read, the
// dollars it cost, anything a program counts. Each measure over the days
// chosen, day by day, and by its attributes, as OpenTelemetry has them.

const spans = [
  { days: 1, label: 'Today' },
  { days: 7, label: 'Last 7 days' },
  { days: 30, label: 'Last 30 days' },
  { days: 90, label: 'Last 90 days' },
];

// The choice of every program: no program is called this
const all = '\u0000all';

const example = 'trace.withAttributes({"region": region}, fn() { trace.measure("shop.revenue", cents.toFloat() / 100.0, "USD", flow.key()); });';

export function MeasuresPage() {
  const [days, setDays] = useState(7);
  const [program, setProgram] = useState(all);
  const measures = useMeasures(days, program === all ? undefined : program);
  // A program with no name noted none in the daemon: not one to choose
  const programs = (measures.data?.programs ?? []).filter((p) => p !== '');
  return (
    <div className="grid gap-6">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div className="grid gap-1">
          <h1 className="text-2xl font-semibold tracking-tight">Measures</h1>
          <p className="text-sm text-muted-foreground">
            What the steps traced with <span className="font-mono">trace.measure</span>: each sample counted once, however many times its step runs.
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          {(programs.length > 1 || program !== all) && (
            <Select value={program} onValueChange={setProgram}>
              <SelectTrigger className="w-44" aria-label="Program">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={all}>All programs</SelectItem>
                {programs.map((p) => (
                  <SelectItem key={p} value={p}>
                    {p}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          )}
          <Select value={String(days)} onValueChange={(v) => setDays(Number(v))}>
            <SelectTrigger className="w-40" aria-label="Span">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {spans.map((s) => (
                <SelectItem key={s.days} value={String(s.days)}>
                  {s.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      </div>

      {measures.isLoading && <Skeleton className="h-64 rounded-xl" />}
      {measures.isError && (
        <p className="rounded-xl border bg-card p-6 text-sm text-muted-foreground">The daemon reads no measures: it keeps nothing for the console.</p>
      )}
      {measures.data && measures.data.measures.length === 0 && <NoMeasures />}
      {measures.data && measures.data.measures.length > 0 && (
        <>
          <section className="grid grid-cols-2 gap-3 lg:grid-cols-4" aria-label="Totals">
            {measures.data.measures.map((m) => (
              <StatTile key={m.name} label={m.name} value={amount(m.total, m.unit)} hint={`${m.count} noted`} />
            ))}
          </section>
          {measures.data.measures.map((m) => (
            <MeasureCard key={m.name} measure={m} />
          ))}
        </>
      )}
    </div>
  );
}

function NoMeasures() {
  return (
    <section className="grid gap-2 rounded-2xl border border-dashed bg-card/60 p-6">
      <h2 className="flex items-center gap-2 text-lg font-semibold">
        <Gauge className="size-5" /> Nothing measured yet
      </h2>
      <p className="max-w-prose text-sm text-muted-foreground">
        A step notes an amount under a name, with its unit and what tells amounts apart. The models of std.llm note their tokens and dollars.
      </p>
      <p className="font-mono text-xs text-muted-foreground">{example}</p>
    </section>
  );
}

function MeasureCard({ measure }: { measure: MeasureStats }) {
  const top = Math.max(...measure.days.map((d) => d.amount), 0);
  return (
    <section className="grid gap-4 rounded-xl border bg-card p-4" aria-label={measure.name}>
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 className="font-mono text-sm font-semibold">{measure.name}</h2>
        <span className="text-sm text-muted-foreground">
          {amount(measure.total, measure.unit)} in all{measure.unit && <span className="font-mono"> · {measure.unit}</span>}
        </span>
      </div>
      <div className="flex h-24 items-end gap-1" role="img" aria-label={`${measure.name}, day by day`}>
        {measure.days.map((d) => (
          <div
            key={d.day}
            title={`${d.day}: ${amount(d.amount, measure.unit)}`}
            className="min-w-1 flex-1 rounded-sm bg-primary/70"
            style={{ height: top > 0 ? `${Math.max((d.amount / top) * 100, d.amount !== 0 ? 4 : 1)}%` : '1%' }}
          />
        ))}
      </div>
      {measure.by.some((s) => Object.keys(s.attributes).length > 0) && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Attributes</TableHead>
              <TableHead className="text-right">Noted</TableHead>
              <TableHead className="text-right">Amount</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {measure.by.map((s) => (
              <TableRow key={JSON.stringify(s.attributes)}>
                <TableCell className="font-mono text-xs">
                  {Object.entries(s.attributes)
                    .map(([k, v]) => `${k}=${v}`)
                    .join(', ') || '—'}
                </TableCell>
                <TableCell className="text-right tabular-nums">{s.count}</TableCell>
                <TableCell className="text-right tabular-nums">{amount(s.total, measure.unit)}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </section>
  );
}

/** An amount with its unit, as a person reads it: $4.20, 12.3k tokens. */
export function amount(n: number, unit: string): string {
  const short = (x: number) =>
    Math.abs(x) >= 1e6 ? `${(x / 1e6).toFixed(1)}M` : Math.abs(x) >= 1e4 ? `${(x / 1e3).toFixed(1)}k` : Number.isInteger(x) ? String(x) : x.toFixed(2);
  if (unit === 'USD') return Math.abs(n) >= 1e4 ? `$${short(n)}` : `$${n.toFixed(2)}`;
  const named = unit.match(/^\{(.+)\}$/);
  if (named) return `${short(n)} ${named[1]}${named[1].endsWith('s') || n === 1 ? '' : 's'}`;
  return unit ? `${short(n)} ${unit}` : short(n);
}

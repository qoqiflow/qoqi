import { ChoiceSelect } from '@/components/ui/select';
import { useEffect, useState } from 'react';
import { ChevronLeft, ChevronRight, ChevronsLeft, Search } from 'lucide-react';
import { Button } from './ui/button';
import { Input } from './ui/input';
import type { Page } from '@/lib/types';

export function SearchInput({ value, onChange, placeholder }: { value: string; onChange: (value: string) => void; placeholder: string }) {
  const [text, setText] = useState(value);
  useEffect(() => setText(value), [value]);
  useEffect(() => {
    if (value === text) return;
    const timer = setTimeout(() => onChange(text), 300);
    return () => clearTimeout(timer);
  }, [text, value, onChange]);
  return (
    <div className="relative min-w-44 flex-1">
      <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" />
      <Input
        type="search"
        value={text}
        className="bg-card pl-9"
        placeholder={placeholder}
        aria-label={placeholder}
        onChange={(e) => setText(e.target.value)}
      />
    </div>
  );
}

export type Update = (key: string, value: string) => void;

export function Paging({ data, limit, set }: { data: Page<unknown>; limit?: string; set: Update }) {
  return (
    <footer className="flex flex-wrap items-center gap-2 border-t px-4 py-3 text-xs text-muted-foreground">
      <span className="mr-auto" aria-live="polite">
        {data.items.length} of {data.total.toLocaleString()} results
      </span>
      {limit && (
        <ChoiceSelect
          label="Rows per page"
          value={limit}
          onChange={(v) => set('limit', v)}
          options={[25, 50, 100].map((n) => ({ value: String(n), label: n + ' / page' }))}
        />
      )}
      <Button
        size="icon"
        variant="ghost"
        aria-label="First page"
        disabled={!data.previous && data.items.length > 0}
        onClick={() => set('cursor', '')}
      >
        <ChevronsLeft />
      </Button>
      <Button
        size="icon"
        variant="outline"
        aria-label="Previous page"
        disabled={!data.previous}
        onClick={() => set('cursor', data.previous!)}
      >
        <ChevronLeft />
      </Button>
      <Button size="icon" variant="outline" aria-label="Next page" disabled={!data.next} onClick={() => set('cursor', data.next!)}>
        <ChevronRight />
      </Button>
    </footer>
  );
}

export function changeQuery(params: URLSearchParams, key: string, value: string) {
  const next = new URLSearchParams(params);
  next.delete('cursor');
  if (value) next.set(key, value);
  else next.delete(key);
  return next;
}

export function dateBounds(params: URLSearchParams) {
  const query = new URLSearchParams(params);
  for (const key of ['from', 'to']) {
    const date = query.get(key);
    if (!date) continue;
    const d = new Date(date + 'T00:00:00');
    if (key === 'to') d.setDate(d.getDate() + 1);
    query.set(key, String(d.getTime()));
  }
  return query;
}

export function Dates({ params, set }: { params: URLSearchParams; set: Update }) {
  return (
    <>
      {['from', 'to'].map((key) => (
        <label key={key} className="grid min-w-0 gap-1 text-xs font-semibold text-muted-foreground capitalize">
          {key}
          <input className="console-select" type="date" value={params.get(key) ?? ''} onChange={(e) => set(key, e.target.value)} />
        </label>
      ))}
    </>
  );
}

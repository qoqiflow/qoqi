import { cn } from '@/lib/utils';
import type { Status } from '@/lib/types';

// The five states of an instance, each with one color everywhere: amber
// asleep, blue running, red for a person, green done, violet ended in
// failure.

export const statusStyle: Record<Status, { dot: string; text: string; soft: string; label: string }> = {
  waiting: { dot: 'bg-warning', text: 'text-warning', soft: 'bg-warning/12 text-warning border-warning/25', label: 'waiting' },
  running: { dot: 'bg-info', text: 'text-info', soft: 'bg-info/12 text-info border-info/25', label: 'running' },
  stopped: {
    dot: 'bg-orange-500',
    text: 'text-orange-700 dark:text-orange-300',
    soft: 'bg-orange-500/10 text-orange-700 dark:text-orange-300 border-orange-500/25',
    label: 'stopped',
  },
  done: { dot: 'bg-success', text: 'text-success', soft: 'bg-success/12 text-success border-success/25', label: 'done' },
  failed: {
    dot: 'bg-rose-500',
    text: 'text-rose-700 dark:text-rose-300',
    soft: 'bg-rose-500/10 text-rose-700 dark:text-rose-300 border-rose-500/25',
    label: 'failed',
  },
};

export function StatusDot({ status, pulse, className }: { status: Status; pulse?: boolean; className?: string }) {
  return (
    <span className={cn('relative inline-flex size-1.5 shrink-0', className)} aria-hidden="true">
      {pulse && <span className={cn('absolute inline-flex size-full animate-ping rounded-full opacity-60', statusStyle[status].dot)} />}
      <span className={cn('relative inline-flex size-1.5 rounded-full', statusStyle[status].dot)} />
    </span>
  );
}

// An instance set aside, its version of a bytecode this qoqi does not
// read, waits for a person to deploy its program again: red, as one
// stopped is, though it is neither stopped nor failed.
const asideStyle = { dot: 'bg-destructive', soft: 'bg-destructive/10 text-destructive border-destructive/25', label: 'aside' };

export function StatusBadge({ status, aside, className }: { status: Status; aside?: boolean; className?: string }) {
  const style = aside ? asideStyle : statusStyle[status];
  return (
    <span className={cn('inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-xs font-semibold capitalize whitespace-nowrap', style.soft, className)}>
      {aside ? (
        <span className={cn('relative inline-flex size-1.5 shrink-0 rounded-full', style.dot)} aria-hidden="true" />
      ) : (
        <StatusDot status={status} pulse={status === 'running'} />
      )}
      {style.label}
    </span>
  );
}

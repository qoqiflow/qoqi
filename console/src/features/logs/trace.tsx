import { span } from '@/lib/time';

// History can include records from a different version of the library.
export function TraceDetails({ label }: { label: string }) {
  const raw = <pre className="mt-1 text-xs whitespace-pre-wrap break-all">{label}</pre>;
  try {
    const record = JSON.parse(label);
    if (typeof record?.name !== 'string' || !['event', 'span', 'measure'].includes(record.kind)) return raw;
    const { name, kind, durationMs, flow, step, caller, data } = record;
    const location = typeof caller?.file === 'string' && Number.isInteger(caller.line)
      ? caller.file + ':' + caller.line
      : undefined;
    return (
      <details className="mt-1 text-xs text-muted-foreground [overflow-wrap:anywhere]">
        <summary className="cursor-pointer space-x-2 leading-6">
          <span className="font-mono text-sm font-medium text-foreground">{name}</span>
          {kind === 'measure' && Number.isFinite(data?.value) && typeof data.unit === 'string' && (
            <span className="rounded bg-muted px-1.5 py-0.5 tabular-nums text-foreground">{data.value} {data.unit}</span>
          )}
          {kind === 'span' && Number.isFinite(durationMs) && (
            <span className="rounded bg-muted px-1.5 py-0.5 tabular-nums">{span(durationMs)}</span>
          )}
          {!flow && typeof record.program?.name === 'string' && <span>Program {record.program.name}</span>}
          {typeof flow?.stage === 'string' && <span>Stage {flow.stage}</span>}
          {typeof step?.name === 'string' && Number.isInteger(step.attempt) && (
            <span>{step.name} · attempt {step.attempt}</span>
          )}
          {location && <span className="font-mono" title={location}>{location.split('/').pop()}</span>}
        </summary>
        <pre className="mt-2 max-h-72 overflow-auto rounded-md bg-muted/60 p-3 whitespace-pre-wrap text-foreground">
          {JSON.stringify(data ?? record, null, 2)}
        </pre>
        {'data' in record && (
          <details className="mt-2">
            <summary className="cursor-pointer">Full record</summary>
            <pre className="mt-1 max-h-72 overflow-auto whitespace-pre-wrap">{JSON.stringify(record, null, 2)}</pre>
          </details>
        )}
      </details>
    );
  } catch {
    return raw;
  }
}

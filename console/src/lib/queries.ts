import { useQuery } from '@tanstack/react-query';
import { useEffect, useMemo, useState } from 'react';
import { api } from './api';
import type { DeployView, Status } from './types';

export function useProgram() {
  return useQuery({ queryKey: ['program'], queryFn: api.program, staleTime: Infinity });
}

/** The versions deployed, the last first: asked again at each deploy. */
export function useDeployments() {
  return useQuery({ queryKey: ['deployments'], queryFn: api.deployments });
}

export function useDiff(seq: number | undefined, from?: number) {
  return useQuery({ queryKey: ['diff', seq, from], queryFn: () => api.diff(seq!, from), enabled: seq !== undefined, staleTime: Infinity });
}

export function useDebounced(value: string, delay = 260) {
  const [result, setResult] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setResult(value), delay);
    return () => clearTimeout(timer);
  }, [value, delay]);
  return result;
}

export function useRuns(params: URLSearchParams, enabled = true, live = true) {
  const query = params.toString();
  return useQuery({ queryKey: [live ? 'runs' : 'paged-runs', query], queryFn: () => api.runs(query), enabled, staleTime: 0 });
}

export function useHistory(params: URLSearchParams, live = true) {
  const query = params.toString();
  return useQuery({ queryKey: [live ? 'history' : 'paged-history', query], queryFn: () => api.history(query) });
}

export function useChildren(parent: string, enabled: boolean) {
  return useQuery({
    queryKey: ['runs', 'children', parent],
    enabled,
    queryFn: async () => {
      const params = new URLSearchParams({ parent, limit: '100' });
      const children = [];
      for (;;) {
        const page = await api.runs(params.toString());
        children.push(...page.items);
        if (!page.next) return children;
        params.set('cursor', page.next);
      }
    },
  });
}

export function useInstance(id: string) {
  return useQuery({ queryKey: ['instance', id], queryFn: () => api.instance(id), enabled: id !== '' });
}

export function useSource(file: string | undefined) {
  return useQuery({
    queryKey: ['source', file],
    queryFn: () => api.source(file ?? ''),
    enabled: !!file,
    staleTime: Infinity,
  });
}

export type Counts = Record<Status, number>;

export function emptyCounts(): Counts {
  return { waiting: 0, running: 0, stopped: 0, done: 0, failed: 0 };
}

/** How many instances are in each status, for all flows and for each. */
export function useCounts() {
  const query = useQuery({ queryKey: ['run-counts'], queryFn: api.counts, staleTime: 3000 });
  return useMemo(() => {
    const all = emptyCounts();
    const byFlow = new Map<string, Counts>();
    for (const [flow, statuses] of Object.entries(query.data?.flows ?? {})) {
      const counts = { ...emptyCounts(), ...statuses };
      byFlow.set(flow, counts);
      for (const status of Object.keys(all) as Status[]) all[status] += counts[status];
    }
    return { all, byFlow, inbox: query.data?.inbox ?? 0, error: query.error, loading: query.isLoading };
  }, [query.data, query.error, query.isLoading]);
}

/** The programs of the editor: deployed, or written here. */
export function useWorkspace() {
  return useQuery({ queryKey: ['workspace'], queryFn: api.workspace });
}

/** What happened over the last days, of a flow or of all. */
export function useStats(days: number, flow = '') {
  return useQuery({ queryKey: ['stats', days, flow], queryFn: () => api.stats(days, flow), refetchInterval: 60_000 });
}

export function useMeasures(days: number, program?: string) {
  return useQuery({
    queryKey: ['measures', days, program ?? ''],
    queryFn: () => api.measures(days, program),
    refetchInterval: 60_000,
  });
}

export function useUsers() {
  return useQuery({ queryKey: ['users'], queryFn: api.users });
}

/** The program each flow is of, as the deploys say. */
export function useFlowPrograms() {
  const deployments = useDeployments();
  return useMemo(() => {
    const of = new Map<string, DeployView>();
    for (const d of deployments.data ?? []) {
      if (!d.serving) continue;
      for (const flow of d.flows ?? []) of.set(flow, d);
    }
    return of;
  }, [deployments.data]);
}

export function useAgents(params: URLSearchParams, enabled = true) {
  const query = params.toString();
  return useQuery({
    queryKey: [params.has('cursor') ? 'paged-agents' : 'agents', query],
    queryFn: () => api.agents(query),
    enabled,
  });
}

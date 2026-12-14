import { changeQuery, dateBounds } from '@/components/paging';

// Leave unknown tokens alone. IDs such as expense:1042 are common.
export function runSearch(params: URLSearchParams, now: number) {
  const query = dateBounds(params);
  const text: string[] = [];
  for (const token of (params.get('q') || '').trim().split(/\s+/)) {
    const field = /^(flow|stage|parent|status|version|instance|field):(.+)$/.exec(token);
    const since = /^after:(\d+)(m|h|d)$/.exec(token);
    const retries = /^retries:>(\d+)$/.exec(token);
    if (field) query.set(field[1], field[2]);
    else if (since) {
      const unit = since[2] === 'd' ? 86400000 : since[2] === 'h' ? 3600000 : 60000;
      query.set('from', String(Math.max(0, now - Number(since[1]) * unit)));
    } else if (retries) query.set('minRetries', String(Number(retries[1]) + 1));
    else if (token === 'inbox:pending') query.set('inbox', '1');
    else if (token) text.push(token);
  }
  if (text.length) query.set('q', text.join(' '));
  else query.delete('q');
  return query;
}

// A control that changes a typed filter must also replace its search
// token. Otherwise a dropdown can show one flow and query another.
export function changeRunFilter(params: URLSearchParams, key: string, value: string) {
  const next = changeQuery(params, key, value);
  if (!params.has('q') || key === 'q') return next;
  const parts = params.get('q')!.split(/\s+/);
  const remaining = parts.filter((part) => {
    if (key === 'inbox') return part !== 'inbox:pending';
    if (key === 'from') return !/^after:\d+[mhd]$/.test(part);
    if (key === 'minRetries') return !/^retries:>\d+$/.test(part);
    return /^(flow|stage|parent|status|version|instance|field):.+$/.exec(part)?.[1] !== key;
  });
  if (remaining.length !== parts.length) {
    const q = remaining.join(' ').trim();
    if (q) next.set('q', q);
    else next.delete('q');
  }
  return next;
}

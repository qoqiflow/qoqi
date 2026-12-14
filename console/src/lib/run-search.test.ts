import { expect, test } from 'vitest';
import { changeQuery, dateBounds } from '@/components/paging';
import { runSearch, changeRunFilter } from './run-search';

test('combines typed filters with a literal business identifier', () => {
  const q = runSearch(
    new URLSearchParams({ q: 'flow:Order status:waiting order:1042 after:24h field:author=lin retries:>1', sort: 'duration' }),
    100_000_000,
  );
  expect(Object.fromEntries(q)).toEqual({
    flow: 'Order',
    status: 'waiting',
    q: 'order:1042',
    from: '13600000',
    field: 'author=lin',
    minRetries: '2',
    sort: 'duration',
  });
});
test('a new filter or page size invalidates the old cursor', () => {
  const q = new URLSearchParams('status=waiting&cursor=stale');
  expect(changeQuery(q, 'flow', 'Order').toString()).toBe('status=waiting&flow=Order');
  expect(changeQuery(q, 'limit', '50').has('cursor')).toBe(false);
  expect(changeQuery(q, 'cursor', 'next').get('cursor')).toBe('next');
});
test('date inputs include all of the final local day', () => {
  const q = dateBounds(new URLSearchParams('from=2026-06-10&to=2026-06-10'));
  expect(Number(q.get('from'))).toBe(new Date(2026, 5, 10).getTime());
  expect(Number(q.get('to'))).toBe(new Date(2026, 5, 11).getTime());
});

test('a direct choice supersedes only the matching search tokens and resets paging', () => {
  const first = new URLSearchParams({ q: 'flow:Old order:1 status:waiting flow:Order', cursor: 'old' });
  const next = changeRunFilter(first, 'flow', 'Shipping');
  expect(Object.fromEntries(runSearch(next, 1))).toEqual({ flow: 'Shipping', q: 'order:1', status: 'waiting' });
  expect(changeRunFilter(first, 'flow', '').get('q')).toBe('order:1 status:waiting');
  expect(changeRunFilter(new URLSearchParams('q=inbox:pending'), 'inbox', '').has('q')).toBe(false);
  expect(first.has('cursor')).toBe(true);
});

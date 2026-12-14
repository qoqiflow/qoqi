import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { expect, test } from 'vitest';
import type { AgentTurn } from '@/lib/types';
import { Summary, Turn } from './agents';

const item: AgentTurn = {
  key: 'k', id: 'order:1', birth: 'b', at: 1234, sessionId: 's', index: 1, status: 'running',
  tokens: 20, outputTokens: 5, calls: 1, elapsedMs: 42, costMicros: 25,
  limits: { turns: 4, calls: 5, totalTokens: 80, outputTokens: 50, elapsedMs: 0, costMicros: 100 },
  turn: {
    model: 'demo', modelMs: 15, usage: { input: 15, output: 5, cacheRead: 0, cacheWrite: 0 },
    calls: [{ name: 'delivery', durationMs: 10, failed: true }],
  },
};

test('shows per-session budgets and links to the right trace source', () => {
  const render = (agent: AgentTurn) => renderToStaticMarkup(<MemoryRouter><Summary agent={agent} /></MemoryRouter>);
  const flow = render(item);
  for (const text of ['1 / 4', '20 / 80', '$0.000025', 'instance=order%3A1', 'birth=b']) expect(flow).toContain(text);
  const plain = render({ ...item, costMicros: null, id: '', birth: 'program:plain' });
  expect(plain).toContain('No pricing');
  expect(plain).toContain('session=plain');
  expect(plain).not.toContain('View execution');
});

test('renders tool outcomes without requiring content and escapes captured text', () => {
  const html = renderToStaticMarkup(<Turn item={{ ...item, answer: '<img>' }} />);
  for (const text of ['demo', '15 ms', 'delivery', 'Failed', '10 ms', 'Tool content was not recorded.', '&lt;img&gt;']) {
    expect(html).toContain(text);
  }
});

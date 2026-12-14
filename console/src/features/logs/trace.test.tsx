import { renderToStaticMarkup } from 'react-dom/server';
import { expect, test } from 'vitest';
import { TraceDetails } from './trace';

test('summarizes spans and exposes their attributes and full metadata', () => {
  const label = JSON.stringify({
    kind: 'span', name: 'analysis', durationMs: 42, spanId: 's1', data: { tokens: 12 },
    flow: { stage: 'review' }, step: { name: 'charge', attempt: 2 }, caller: { file: '/app/main.qi', line: 8 },
  });
  const html = renderToStaticMarkup(<TraceDetails label={label} />);
  for (const value of ['analysis', '42 ms', 'Stage review', 'charge · attempt 2', 'main.qi:8', 'tokens', 's1']) {
    expect(html).toContain(value);
  }
});

test('falls back to escaped text for incomplete or unrecognized traces', () => {
  for (const label of ['<broken>', '{"name":{},"kind":"event"}', 'null']) {
    const html = renderToStaticMarkup(<TraceDetails label={label} />);
    expect(html).toContain('<pre');
    expect(html).not.toContain('<broken>');
  }
});

test('shows the value of a small cost without rounding it to zero', () => {
  const label = JSON.stringify({ kind: 'measure', name: 'session.cost', data: { value: 0.000042, unit: 'USD' } });
  const html = renderToStaticMarkup(<TraceDetails label={label} />);
  expect(html).toContain('0.000042 USD');
  expect(html).toContain('session.cost');
});

test('identifies the source of standalone events', () => {
  const label = JSON.stringify({ kind: 'event', name: 'ModelUsage', program: { name: 'invoice' }, data: { tokens: 8 } });
  const html = renderToStaticMarkup(<TraceDetails label={label} />);
  expect(html).toContain('Program invoice');
  expect(html).toContain('ModelUsage');
});

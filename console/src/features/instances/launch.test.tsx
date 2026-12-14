import { cleanup, fireEvent, render, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, expect, test, vi } from 'vitest';
import { LaunchProvider, useLaunch } from './launch';

const api = vi.hoisted(() => ({ start: vi.fn(), check: vi.fn() }));
vi.mock('@/lib/api', () => ({ api }));
vi.mock('@/lib/queries', () => ({
  useProgram: () => ({
    data: { flows: [{ name: 'Cart', returns: { text: 'Int' }, fields: [{ name: 'prices', type: { kind: 'dict', text: 'Dict<Int>' } }] }] },
  }),
}));

function Open() {
  const launch = useLaunch();
  return <button onClick={() => launch({ flow: 'Cart' })}>Open</button>;
}

afterEach(cleanup);

test('only the verified revision can be started by click or keyboard', async () => {
  api.check.mockResolvedValue({});
  api.start.mockReturnValue(new Promise(() => {}));
  const c = render(<MemoryRouter><LaunchProvider><Open /></LaunchProvider></MemoryRouter>);
  fireEvent.click(c.getByText('Open'));
  const input = document.querySelector('textarea')!;
  const button = document.querySelector<HTMLButtonElement>('button[type=submit]')!;
  const shortcut = () => fireEvent.keyDown(input, { key: 'Enter', ctrlKey: true });
  await waitFor(() => expect(button.disabled).toBe(false));
  fireEvent.change(input, { target: { value: '{"price":' } });
  expect(button.disabled).toBe(true);
  shortcut();
  fireEvent.click(button);
  fireEvent.change(input, { target: { value: '{"price":4}' } });
  shortcut();
  expect(api.start).not.toHaveBeenCalled();
  await waitFor(() => expect(button.disabled).toBe(false));
  shortcut();
  fireEvent.click(button);
  expect(api.start).toHaveBeenCalledTimes(1);
  expect(api.start).toHaveBeenCalledWith('Cart', '', { prices: { price: 4 } });
});

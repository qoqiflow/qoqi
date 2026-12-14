import { cleanup, fireEvent, render } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import { TryPanel } from './try-panel';

afterEach(cleanup);

test('switching flows keeps fields and step answers in their own draft', async () => {
  const c = render(<TryPanel open onOpenChange={vi.fn()} program="shop" flows={['Buy', 'Ship']} files={{}} />);
  const select = async (name: string) => {
    fireEvent.keyDown(c.getByRole('combobox', { name: 'Flow' }), { key: 'ArrowDown' });
    fireEvent.keyDown(await c.findByRole('option', { name }), { key: 'Enter' });
  };
  fireEvent.change(await c.findByDisplayValue('{}'), { target: { value: '{"id":1}' } });
  fireEvent.click(c.getByText('Answer for a step'));
  fireEvent.change(c.getByPlaceholderText('charge'), { target: { value: 'reserve' } });
  await select('Ship');
  expect(c.getByDisplayValue('{}')).toBeTruthy();
  expect(c.queryByDisplayValue('reserve')).toBeNull();
  await select('Buy');
  expect(c.getByDisplayValue('{"id":1}')).toBeTruthy();
  expect(c.getByDisplayValue('reserve')).toBeTruthy();
});

import { cleanup, fireEvent, render } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import { ChoiceSelect } from './select';

afterEach(cleanup);

test('empty filters and names containing the value prefix stay distinct', async () => {
  const onChange = vi.fn();
  const options = [{ value: '', label: 'All flows' }, { value: 'v:Order', label: 'Order' }];
  const field = (value: string) => <ChoiceSelect label="Flow" value={value} options={options} onChange={onChange} />;
  const view = render(field('v:Order'));
  const trigger = view.getByRole('combobox', { name: 'Flow' });
  expect(trigger.textContent).toContain('Order');
  fireEvent.keyDown(trigger, { key: 'ArrowDown' });
  const all = await view.findByRole('option', { name: 'All flows' });
  fireEvent.keyDown(all, { key: 'Enter' });
  expect(onChange).toHaveBeenCalledWith('');
  view.rerender(field(''));
  expect(trigger.textContent).toContain('All flows');
});

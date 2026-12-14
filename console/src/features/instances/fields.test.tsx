import { cleanup, fireEvent, render } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, expect, test } from 'vitest';
import type { Data, Program, Type } from '@/lib/types';
import { Editor, hasInvalidJson, initial } from './fields';

afterEach(cleanup);

const program: Program = { entry: '', flows: [], steps: [], types: {}, files: [] };

function Form({ type, start }: { type: Type; start: Data }) {
  const [value, setValue] = useState(start);
  return (
    <>
      <Editor type={type} value={value} onChange={setValue} program={program} path="amounts" />
      <output>{hasInvalidJson(value) ? 'invalid' : JSON.stringify(value)}</output>
    </>
  );
}

test('removing an item keeps the displayed number in sync', () => {
  const type: Type = { kind: 'array', elem: { kind: 'int', text: 'Int' }, text: '[Int]' };
  const c = render(<Form type={type} start={[10, 20]} />);
  fireEvent.click(c.getByLabelText('remove amounts[0]'));
  expect(c.container.querySelector('output')!.textContent).toBe('[20]');
  expect(c.container.querySelector('input')!.value).toBe('20');
});

test('invalid JSON replaces the last valid payload until corrected', () => {
  const c = render(<Form type={{ kind: 'dict', text: 'Dict<Int>' }} start={{ price: 3 }} />);
  const field = c.container.querySelector('textarea')!;
  fireEvent.change(field, { target: { value: '{"price":' } });
  expect(field.getAttribute('aria-invalid')).toBe('true');
  expect(c.container.querySelector('output')!.textContent).toBe('invalid');
  fireEvent.change(field, { target: { value: '{"price":4}' } });
  expect(c.container.querySelector('output')!.textContent).toBe('{"price":4}');
});

test('a recursive enum starts on a finite alternative', () => {
  const chain: Type = { kind: 'enum', name: 'Chain', text: 'Chain' };
  const variants = [{ name: 'More', values: [{ name: '0', type: chain }] }, { name: 'End' }];
  const types: Program['types'] = { Chain: { kind: 'enum', name: 'Chain', text: 'Chain', variants } };
  expect(initial(chain, { ...program, types })).toBe('End');
});

import { cleanup, fireEvent, render, waitFor } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter, Routes, Route } from 'react-router-dom';
import { TooltipProvider } from '@/components/ui/tooltip';
import { EditorPage } from './editor';

const files = vi.hoisted(() => new Map<string, string>());
vi.mock('@/auth/auth', () => ({ useAuth: () => ({ prefs: {} }) }));
vi.mock('@/lib/api', () => ({
  api: {
    workspace: async () => [{ program: 'A' }, { program: 'B' }],
    open: async (p: string) => ({ files: [{ file: p + '.qi', text: files.get(p) ?? 'before' + p }] }),
    checkDraft: async () => ({ ok: true, problems: [], flows: [] }),
    saveFile: async (p: string, _file: string, text: string) => files.set(p, text),
  },
}));
vi.mock('./code-editor', () => ({
  CodeEditor: ({ value, onChange }: { value: string; onChange: (text: string) => void }) => (
    <textarea value={value} onChange={(e) => onChange(e.target.value)} />
  ),
}));

afterEach(() => {
  cleanup();
  files.clear();
});

test.each([true, false])('navigation preserves edits with autosave completed = %s', async (saved) => {
  const c = render(
    <QueryClientProvider client={new QueryClient()}>
      <TooltipProvider>
        <MemoryRouter initialEntries={['/editor/A']}>
          <Routes><Route path="/editor/:program" element={<EditorPage />} /></Routes>
        </MemoryRouter>
      </TooltipProvider>
    </QueryClientProvider>,
  );
  fireEvent.change(await c.findByDisplayValue('beforeA'), { target: { value: 'afterA' } });
  if (saved) await waitFor(() => expect(files.get('A')).toBe('afterA'), { timeout: 2500 });
  fireEvent.click(c.getByText('B'));
  await c.findByDisplayValue('beforeB');
  fireEvent.click(c.getByText('A'));
  await c.findByDisplayValue('afterA');
  expect(files.get('A')).toBe('afterA');
});

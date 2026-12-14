import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, render, waitFor } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import { AuthGate, useAuth } from './auth';

const api = vi.hoisted(() => ({ auth: vi.fn() }));
vi.mock('@/lib/api', () => ({ api, whenSignedOut: vi.fn() }));
vi.mock('./login', () => ({ LoginPage: () => <span>Signed out</span> }));
vi.mock('./renew', () => ({ RenewPage: () => null }));

afterEach(() => {
  cleanup();
  localStorage.clear();
});

function Current() {
  return <span>{useAuth().who}</span>;
}

test('expiry removes old form data and account-specific cached responses before the next login', async () => {
  const client = new QueryClient();
  localStorage.setItem('qoqi-last:Order', '{"customer":"private"}');
  localStorage.setItem('unrelated', 'unchanged');
  api.auth.mockResolvedValueOnce({ accounts: true, me: { user: 'ada' } });
  const app = render(<QueryClientProvider client={client}><AuthGate><Current /></AuthGate></QueryClientProvider>);
  await app.findByText('ada');
  expect(localStorage.getItem('qoqi-last:Order')).toBeNull();
  expect(localStorage.getItem('unrelated')).toBe('unchanged');
  client.setQueryData(['detail', 'Order'], { customer: 'private' });
  client.setQueryData(['auth'], { accounts: true });
  await app.findByText('Signed out');
  await waitFor(() => expect(client.getQueryData(['detail', 'Order'])).toBeUndefined());
  client.setQueryData(['auth'], { accounts: true, me: { user: 'bob' } });
  await app.findByText('bob');
  expect(localStorage.getItem('qoqi-last:Order')).toBeNull();
});

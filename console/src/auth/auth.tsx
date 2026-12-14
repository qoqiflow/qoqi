import { toast } from 'sonner';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react';
import { api, whenSignedOut } from '@/lib/api';
import type { AuthState, Prefs, Principal } from '@/lib/types';
import { LoginPage } from './login';
import { RenewPage } from './renew';
import { AuthCard, Splash } from './splash';

// Who is at the console. People sign in with a name and a password: the
// console starts with admin, password admin, and whoever signs in with a
// password given them chooses one of their own before anything else.

interface Auth {
  state: AuthState;
  me: Principal;
  /** What to call the person. */
  who: string;
  // Volatile state for this login, never persisted in browser storage.
  editingSession: object;
  prefs: Prefs;
  setPrefs: (next: Partial<Prefs>) => void;
  signOut: () => Promise<void>;
}

const AuthContext = createContext<Auth | null>(null);

const localPrefsKey = 'qoqi-prefs';

function localPrefs(): Prefs {
  try {
    return JSON.parse(localStorage.getItem(localPrefsKey) ?? '{}') as Prefs;
  } catch {
    return {};
  }
}

// Remove payloads saved by older versions, including those of flows
// that have since been retired.
function purgeOldForms() {
  try {
    for (const key of Object.keys(window.localStorage)) {
      if (key.startsWith('qoqi-last:')) window.localStorage.removeItem(key);
    }
  } catch {
    // Storage may be disabled.
  }
}

export function AuthGate({ children }: { children: ReactNode }) {
  const client = useQueryClient();
  const state = useQuery({ queryKey: ['auth'], queryFn: api.auth, staleTime: Infinity, retry: 2 });

  useEffect(() => {
    purgeOldForms();
    whenSignedOut(() => client.invalidateQueries({ queryKey: ['auth'] }));
  }, [client]);

  // Only actual interaction renews idle sessions. Background polling
  // and the event stream must not keep an unattended console signed in.
  useEffect(() => {
    if (!state.data?.me?.user) return;
    let touched = Date.now();
    const activity = () => {
      if (Date.now() - touched < 60_000) return;
      touched = Date.now();
      void client.invalidateQueries({ queryKey: ['auth'] });
    };
    window.addEventListener('keydown', activity);
    window.addEventListener('pointerdown', activity);
    return () => {
      window.removeEventListener('keydown', activity);
      window.removeEventListener('pointerdown', activity);
    };
  }, [client, state.data?.me?.user]);

  const [prefs, setPrefsState] = useState<Prefs>(localPrefs);
  useEffect(() => {
    if (state.data && !state.data.me?.user) {
      // On expiry the next person signs in without reloading the page.
      client.removeQueries({ predicate: q => q.queryKey[0] !== 'auth' });
      client.getMutationCache().clear();
      setPrefsState(localPrefs());
    }
    if (state.data?.me?.user) {
      const saved = state.data.prefs;
      setPrefsState(p => ({ ...p, ...saved, runViews: saved?.runViews, runColumns: saved?.runColumns }));
    }
  }, [client, state.data]);

  const setPrefs = useCallback(
    (next: Partial<Prefs>) => {
      setPrefsState((p) => {
        const merged = { ...p, ...next };
        try {
          // A saved filter may contain a business identifier. Keep it on the account only.
          localStorage.setItem(localPrefsKey, JSON.stringify({ ...merged, runViews: undefined, runColumns: undefined }));
        } catch {
          // Kept for this visit only
        }
        if (state.data?.me?.user) api.prefs(merged as Record<string, unknown>).catch(() => undefined);
        return merged;
      });
    },
    [state.data?.me?.user],
  );

  const signOut = useCallback(async () => {
    purgeOldForms();
    try {
      await api.logout();
    } catch {
      toast.error('Sign out failed. Check your connection and try again.');
      return;
    }
    client.clear();
    location.assign('/');
  }, [client]);

  const editingSession = useMemo(() => ({}), [state.data?.me?.user, state.data?.me?.renew]);
  const value = useMemo<Auth | null>(() => {
    const me = state.data?.me;
    if (!me?.user || me.renew) return null;
    return { state: state.data!, me, who: me.user, editingSession, prefs, setPrefs, signOut };
  }, [state.data, editingSession, prefs, setPrefs, signOut]);

  if (state.isLoading) return <Splash />;
  if (state.isError || !state.data) return <Splash failed retry={() => state.refetch()} />;
  if (!state.data.accounts) {
    return <AuthCard title="This daemon has no console" hint="It was started without the console's tables: qoqi serve keeps them in its store." >{null}</AuthCard>;
  }
  if (state.data.me?.user && state.data.me.renew) return <RenewPage name={state.data.me.user} onSignOut={signOut} />;
  if (!value) return <LoginPage />;
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): Auth {
  const auth = useContext(AuthContext);
  if (!auth) throw new Error('useAuth outside AuthGate');
  return auth;
}

import { QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { BrowserRouter, Navigate, useLocation } from 'react-router';

import { ApiError, currentAccount } from '../api/client';
import { Failure } from '../components/Failure';
import { t } from '../i18n';
import { SignIn } from '../pages/SignIn';
import { OwnerSetup } from '../pages/Welcome';
import { Shell } from './Shell';

// Gate shows the application to someone signed in, the setup page while there
// is no owner account, and the sign-in page to anyone else. The server decides what each may do; this only decides what is
// drawn.
function Gate() {
  const account = useQuery({ queryKey: ['me'], queryFn: currentAccount });
  const { pathname } = useLocation();

  if (account.isPending) return <p className="centred">{t('app.loading')}</p>;
  if (account.error instanceof ApiError && account.error.code === 'setup_required') {
    return pathname === '/welcome' ? <OwnerSetup /> : <Navigate to="/welcome" replace />;
  }
  if (account.isError) return <Failure error={account.error} retry={() => void account.refetch()} />;
  return account.data ? <Shell account={account.data} /> : <SignIn />;
}

export function App() {
  const [queries] = useState(() => new QueryClient({ defaultOptions: { queries: { retry: false } } }));
  return (
    <QueryClientProvider client={queries}>
      <BrowserRouter>
        <Gate />
      </BrowserRouter>
    </QueryClientProvider>
  );
}

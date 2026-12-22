'use client';

import { QueryClientProvider } from '@tanstack/react-query';
import { useState } from 'react';
import { PublicConfigProvider, type PublicConfig } from '@/lib/client/config';
import { makeQueryClient } from '@/lib/client/live';
import { WalletProvider } from '@/lib/client/wallet';

export function AppProviders({ config, children }: { config: PublicConfig; children: React.ReactNode }) {
  const [client] = useState(makeQueryClient);
  return (
    <PublicConfigProvider value={config}>
      <QueryClientProvider client={client}>
        <WalletProvider>{children}</WalletProvider>
      </QueryClientProvider>
    </PublicConfigProvider>
  );
}

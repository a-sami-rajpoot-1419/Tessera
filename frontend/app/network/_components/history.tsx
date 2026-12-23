'use client';

import { Notice } from '@/components/ui/Notice';

/** Names where a history list comes from: the index, and Sepolia's blocks above it when read. */
export const historyLabel = (sepoliaLive: boolean | undefined) => (sepoliaLive ? 'index and newest Sepolia blocks' : 'index');

/** Says that history stops at Sepolia's last finalized block, when its newest could not be read. */
export function SepoliaUnread({ sepoliaLive }: { sepoliaLive: boolean | undefined }) {
  if (sepoliaLive !== false) return null;
  return (
    <Notice tone="warn" title="Sepolia is not answering">
      Until it does, history and counts here stop at the last block Ethereum has finalized.
    </Notice>
  );
}

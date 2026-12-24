import { notFound } from 'next/navigation';
import { getAddress, isAddress } from 'viem';
import { RelayerPage } from '../../_components/RelayerPage';

type Props = { params: Promise<{ address: string }> };

export async function generateMetadata({ params }: Props) {
  const { address } = await params;
  return { robots: { index: false, follow: true }, title: isAddress(address, { strict: false }) ? `Relayer ${getAddress(address).slice(0, 10)}…` : 'Relayer' };
}

export default async function Page({ params }: Props) {
  const { address } = await params;
  if (!isAddress(address, { strict: false })) notFound();
  return <RelayerPage address={getAddress(address)} />;
}

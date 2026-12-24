import { notFound } from 'next/navigation';
import { TransferPage } from '../../_components/TransferPage';

type Props = { params: Promise<{ id: string }> };

const TRANSFER_ID = /^0x[0-9a-fA-F]{64}$/;

export async function generateMetadata({ params }: Props) {
  const { id } = await params;
  return { robots: { index: false, follow: true }, title: TRANSFER_ID.test(id) ? `Transfer ${id.slice(0, 10)}…` : 'Transfer' };
}

export default async function Page({ params }: Props) {
  const { id } = await params;
  if (!TRANSFER_ID.test(id)) notFound();
  return <TransferPage id={id.toLowerCase()} />;
}

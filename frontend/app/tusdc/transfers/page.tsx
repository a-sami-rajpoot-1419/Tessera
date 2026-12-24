import { TransfersPage } from '../_components/TransfersPage';

export const metadata = { title: 'My transfers', robots: { index: false, follow: true } };

type Props = { searchParams: Promise<{ account?: string | string[] }> };

export default async function Page({ searchParams }: Props) {
  const { account } = await searchParams;
  return <TransfersPage watch={typeof account === 'string' ? account.trim() : null} />;
}

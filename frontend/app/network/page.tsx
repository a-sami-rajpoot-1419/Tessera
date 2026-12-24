import { Overview } from './_components/Overview';

export const metadata = {
  title: 'Overview',
  description: 'Live state of the Tessera network: light clients, relayers online, headers and slashes, read from the chains and the index.',
};

export default function NetworkOverviewPage() {
  return <Overview />;
}

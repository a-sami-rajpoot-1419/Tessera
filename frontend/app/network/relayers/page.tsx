import { RelayersPage } from '../_components/RelayersPage';

export const metadata = {
  title: 'Relayers',
  description: 'Every relayer reporting to Tessera, with its roles, sync, bond and last signed report.',
};

export default function Page() {
  return <RelayersPage />;
}

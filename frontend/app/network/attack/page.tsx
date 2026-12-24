import { AttackPage } from '../_components/AttackPage';

export const metadata = {
  title: 'Attack demo',
  description: 'Forge a block header on a public testnet and watch independent relayers prove it false and take the bond.',
};

export default function Page() {
  return <AttackPage />;
}

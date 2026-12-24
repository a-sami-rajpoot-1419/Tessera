import { BondsPage } from '../_components/BondsPage';

export const metadata = {
  title: 'Bonds & slashing',
  description: 'Relayer bonds on Sepolia and every slash: who submitted a forged header, who proved it false, and where the bond went.',
};

export default function Page() {
  return <BondsPage />;
}

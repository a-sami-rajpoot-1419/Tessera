import { FaucetPage } from '../_components/FaucetPage';

export const metadata = {
  title: 'Faucet',
  description: 'Claim free test tUSDC on Sepolia to try the Tessera bridge. The token has no value.',
};

export default function Page() {
  return <FaucetPage />;
}

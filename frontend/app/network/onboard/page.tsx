import { OnboardPage } from '../_components/OnboardPage';

export const metadata = {
  title: 'Onboard a relayer',
  description: 'Run a Tessera relayer in five steps: choose roles, bond, configure, start and check that it is live.',
};

export default function Page() {
  return <OnboardPage />;
}

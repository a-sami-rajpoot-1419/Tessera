import { HeadersPage } from '../_components/HeadersPage';

export const metadata = {
  title: 'Headers',
  description: 'Headers submitted to the Sepolia light client: which are in their challenge window, finalized or rejected, and by whom.',
};

export default function Page() {
  return <HeadersPage />;
}

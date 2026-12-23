import { docNav } from '@/lib/docs';
import { DocsSidebar } from './_components/DocsSidebar';

export default function DocsLayout({ children }: { children: React.ReactNode }) {
  return (
    <div className="mx-auto max-w-7xl px-4 py-8 sm:px-6 lg:py-10">
      <div className="grid gap-8 lg:grid-cols-[240px_1fr] lg:gap-12">
        <DocsSidebar groups={docNav} />
        <div className="min-w-0">{children}</div>
      </div>
    </div>
  );
}

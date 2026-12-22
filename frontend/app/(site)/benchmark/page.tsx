import type { Metadata } from 'next';
import { benchmarks } from '@/lib/benchmarks';
import BenchmarkView from './_components/BenchmarkView';

export const metadata: Metadata = {
  title: 'Benchmarks · Tessera',
  description: 'Gas and latency measured on Tessera’s code, with the raw data and commit behind every figure.',
};

// Every figure comes from the committed summary (benchmarks/report.py over benchmarks/data).
export default function BenchmarkPage() {
  return <BenchmarkView data={benchmarks} />;
}

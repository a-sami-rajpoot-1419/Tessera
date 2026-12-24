import 'server-only';
import { serverEnv } from './env';
import { loadDeployment, type Deployment } from './manifest';

// The process's deployment manifest, read once. A failed read is not cached, so a manifest
// that appears after start-up is picked up by the next request.

let pending: Promise<Deployment> | undefined;

export function deployment(): Promise<Deployment> {
  if (!pending) {
    const { deploymentsDir, network } = serverEnv();
    pending = loadDeployment(deploymentsDir, network).catch((err) => {
      pending = undefined;
      throw err;
    });
  }
  return pending;
}

/**
 * Where this deployment starts on each chain. The index keeps every deployment it ever
 * followed, so lists and totals read only rows from here on; a single transfer or header is
 * found by its ID whenever it happened.
 */
export async function deploymentStart(): Promise<{ sepolia: number; neutron: number }> {
  const d = await deployment();
  return { sepolia: d.sepolia.start_block, neutron: d.neutron.start_height };
}

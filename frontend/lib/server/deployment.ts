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

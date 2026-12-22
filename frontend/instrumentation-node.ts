import { ConfigError, serverEnv } from '@/lib/server/env';
import { deployment } from '@/lib/server/deployment';
import { log } from '@/lib/server/log';

// Node.js-only start-up check, imported by instrumentation.ts. Next.js keeps serving after
// register() throws, so the process exits itself and the platform marks the deploy failed.
export async function checkStartup() {
  try {
    serverEnv();
    await deployment();
  } catch (err) {
    log.error('server cannot start', err, err instanceof ConfigError ? { problems: err.problems } : {});
    process.exit(1);
  }
}

// Runs once when the server starts. A misconfigured deployment stops here, with every
// problem listed, instead of answering visitors with errors.
export async function register() {
  if (process.env.NEXT_RUNTIME === 'nodejs') {
    const { checkStartup } = await import('./instrumentation-node');
    await checkStartup();
  }
}

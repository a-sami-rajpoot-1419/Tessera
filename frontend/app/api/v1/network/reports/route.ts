import { indexFailure, sql, sqlState } from '@/lib/server/db';
import { deployment } from '@/lib/server/deployment';
import { serverEnv } from '@/lib/server/env';
import { ApiError } from '@/lib/server/errors';
import { json, readJson, route } from '@/lib/server/http';
import { log } from '@/lib/server/log';
import { bondedBalance } from '@/lib/server/network';
import { verifyEnvelope } from '@/lib/server/report';

// A relayer's signed report (relayer/internal/report). Accepted only when the EIP-712
// signature verifies, the report is fresh and newer than the stored one, and the signer
// holds at least the minimum bond in BondManager right now.

const MAX_BODY_BYTES = 4096;

export const POST = route('network.reports', async (req, _ctx, ref) => {
  const dep = await deployment();
  const body = await readJson(req, MAX_BODY_BYTES);
  const v = await verifyEnvelope(body, {
    network: serverEnv().network,
    bech32Prefix: dep.neutron.chain.bech32_prefix,
    chainId: dep.sepolia.chain_id,
    bondManager: dep.sepolia.contracts.bond_manager,
    nowSeconds: Math.floor(Date.now() / 1000),
  });

  const { bonded, minBond } = await bondedBalance(dep, v.signer);
  if (bonded < minBond) {
    throw new ApiError('NOT_BONDED', `${v.signer} holds less than the minimum bond (${minBond} wei) in BondManager.`);
  }

  const r = v.report;
  // Written once, not retried: after a lost connection the row may already be stored, and
  // the relayer's next report supersedes this one anyway.
  try {
    await sql()`select tessera_web_api.record_relayer_report(
      ${Buffer.from(v.signer.slice(2), 'hex')}, ${v.neutronAddress ? Buffer.from(v.neutronAddress) : null},
      ${r.operator}, ${r.roles}, ${r.version},
      ${r.sepoliaBlock || null}, ${r.neutronHeight || null}, ${v.issuedAt})`;
  } catch (err) {
    switch (sqlState(err)) {
      case 'TS005':
        throw new ApiError('STALE_REPORT', 'The report’s issuedAt is too far from the current time. Check the relayer’s clock.');
      case 'TS006':
        throw new ApiError('STALE_REPORT', 'A newer report from this relayer is already stored.');
      case '23514':
        throw new ApiError('BAD_REQUEST', 'The report has a value the index does not accept.');
    }
    const unavailable = indexFailure(err);
    if (unavailable) throw unavailable;
    if (sqlState(err) === undefined) {
      log.warn('report not stored: database unavailable', { ref });
      throw new ApiError('INDEX_UNAVAILABLE', 'The activity index is not answering right now.', 30);
    }
    throw err;
  }
  log.info('relayer report accepted', { ref, signer: v.signer, operator: r.operator });
  return json({ accepted: true, signer: v.signer }, { status: 202, ref });
});

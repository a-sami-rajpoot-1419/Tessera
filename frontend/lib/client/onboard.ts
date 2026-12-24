// The relayer's configuration as the onboarding guide writes it. It mirrors
// relayer/internal/config (which roles need which keys and endpoints); a unit test checks
// the two agree. Secrets are never filled in: their lines are left for the operator's server.

export const ROLES = ['indexer', 'header-relay', 'watcher', 'eth-updater', 'executor'] as const;
export type Role = (typeof ROLES)[number];

export const NEEDS_EVM_KEY: readonly Role[] = ['header-relay', 'watcher', 'executor'];
export const NEEDS_NEUTRON_KEY: readonly Role[] = ['eth-updater', 'executor'];
export const NEEDS_BEACON: readonly Role[] = ['eth-updater'];

export const ROLE_INFO: Record<Role, { summary: string; bond: boolean }> = {
  watcher: {
    summary: 'Checks every signature of every submitted header and challenges a forged one, earning half the slashed bond.',
    bond: false,
  },
  executor: {
    summary: 'Proves and delivers waiting messages in both directions and earns each message’s fee.',
    bond: false,
  },
  'header-relay': {
    summary: 'Submits the Cosmos chain’s headers to Sepolia. Each pending header locks one minimum bond until its window ends.',
    bond: true,
  },
  'eth-updater': {
    summary: 'Applies Sepolia sync-committee updates to the eth-light-client on the Cosmos chain. Needs a beacon API.',
    bond: false,
  },
  indexer: {
    summary: 'Copies both chains’ contract events into its database, and reports its sync heights to this console.',
    bond: false,
  },
};

/** Same rule as the relayer's TESSERA_OPERATOR check. */
export const OPERATOR_NAME = /^[a-z0-9][a-z0-9-]{0,62}$/;

export type EnvInput = {
  roles: readonly Role[];
  operator: string;
  env: 'devnet' | 'testnet';
  network: string;
  /** The website the relayer sends its signed reports to. */
  reportUrl: string;
};

const needs = (roles: readonly Role[], list: readonly Role[]) => roles.some((r) => list.includes(r));

/** relayer.env for these roles: every required key, secrets as empty lines to fill. */
export function relayerEnv(i: EnvInput): string {
  const lines = [
    '# Tessera relayer: written by the network console. Keep this file on your server only.',
    `# Roles: ${i.roles.join(',')}`,
    `TESSERA_ENV=${i.env}`,
    `TESSERA_NETWORK=${i.network}`,
    'TESSERA_DEPLOYMENTS_DIR=./deployments',
    `TESSERA_OPERATOR=${i.operator}`,
    '# How often each role polls the chains (1s to 5m).',
    'TESSERA_POLL_INTERVAL=6s',
    '# Health and metrics listener: keep it private.',
    'TESSERA_HTTP_ADDR=127.0.0.1:9090',
    '# Your own endpoints. Outside devnet they must be https.',
    'SEPOLIA_RPC_URL=',
    'NEUTRON_RPC_URL=',
    '# Your relayer database (tessera_relayer role); `tessera migrate` sets it up.',
    'TESSERA_DATABASE_URL=',
    '# Signed reports, every 30 s, so this console lists you.',
    `TESSERA_REPORT_URL=${i.reportUrl}`,
    // The report signer is the EVM key, so it is needed whenever reports are sent.
    '# Secret: the bonded Sepolia key (32 bytes hex).',
    'RELAYER_EVM_PRIVATE_KEY=',
  ];
  if (needs(i.roles, NEEDS_NEUTRON_KEY)) {
    lines.push('# Secret: BIP-39 phrase of the Cosmos-chain account that pays gas.', 'RELAYER_NEUTRON_MNEMONIC=');
  }
  if (i.roles.includes('executor')) {
    lines.push('# Optional: smallest fee to deliver for, in tUSDC base units. Empty delivers every message.', 'TESSERA_MIN_FEE=');
  }
  if (needs(i.roles, NEEDS_BEACON)) {
    lines.push('# Beacon API with the light-client endpoints.', 'SEPOLIA_BEACON_URL=');
  }
  return `${lines.join('\n')}\n`;
}

/** The commands that build, set up and start the relayer with these roles. */
export function runCommands(repoUrl: string, network: string, roles: readonly Role[]): string {
  return [
    `git clone ${repoUrl}.git && cd Tessera/relayer`,
    'go build -o tessera ./cmd/tessera',
    `mkdir -p deployments && cp ~/Downloads/${network}.json deployments/`,
    'cp ~/Downloads/relayer.env . && chmod 600 relayer.env   # fill in the empty lines',
    'set -a; . ./relayer.env; set +a',
    'TESSERA_DATABASE_ADMIN_URL=… ./tessera migrate        # once per schema change',
    `./tessera run --roles ${roles.join(',')}`,
  ].join('\n');
}

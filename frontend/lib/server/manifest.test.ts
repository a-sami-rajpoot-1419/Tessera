import { toBech32 } from '@cosmjs/encoding';
import { describe, expect, it } from 'vitest';
import { domainOf, gasFee, loadDeployment, neutronBytes, parseDeployment } from './manifest';

const contract = (b: number) => toBech32('neutron', new Uint8Array(32).fill(b));
const evm = (b: number) => `0x${b.toString(16).padStart(2, '0').repeat(20)}`;

function manifest() {
  return {
    network: 'devnet',
    version: 2,
    sepolia: {
      chain_id: 31337,
      domain: domainOf('eip155:31337'),
      start_block: 17,
      contracts: {
        outbox: evm(1),
        inbox: evm(2),
        tendermint_light_client: evm(3),
        bond_manager: evm(4),
        bridge_vault: evm(5),
        tusdc: evm(6),
      },
    },
    neutron: {
      chain_id: 'tessera-local-1',
      domain: domainOf('cosmos:tessera-local-1'),
      start_height: 1,
      chain: {
        name: 'Neutron',
        bech32_prefix: 'neutron',
        fee_denom: 'untrn',
        fee_symbol: 'NTRN',
        fee_decimals: 6,
        gas_price: '0.01',
      } as Record<string, unknown>,
      contracts: { outbox: contract(1), inbox: contract(2), eth_light_client: contract(3), bridge_mint: contract(4) },
    },
  };
}

const parse = (m: unknown) => parseDeployment(JSON.stringify(m));

describe('parseDeployment', () => {
  it('accepts a valid manifest and checksums EVM addresses', () => {
    const d = parse(manifest());
    expect(d.sepolia.contracts.tusdc).toBe('0x0606060606060606060606060606060606060606');
  });

  it('matches the Go domain for Sepolia', () => {
    // relayer/internal/deployments: keccak256("eip155:11155111").
    expect(domainOf('eip155:11155111')).toMatch(/^0x[0-9a-f]{64}$/);
    expect(domainOf('eip155:31337')).toBe('0x318e51c37247d03bad135571413b06a083591bcc680967d80bf587ac928cf369');
  });

  it('refuses unknown fields, so a typo cannot leave an address unset', () => {
    const m = manifest() as Record<string, unknown>;
    m.extra = 1;
    expect(() => parse(m)).toThrow(/extra|Unrecognized/i);
    const n = manifest();
    (n.sepolia.contracts as Record<string, string>).bridge_vualt = evm(7);
    expect(() => parse(n)).toThrow();
  });

  it('refuses a domain that is not the chain ID hash', () => {
    const m = manifest();
    m.neutron.domain = domainOf('cosmos:other-1');
    expect(() => parse(m)).toThrow(/neutron\.domain/);
  });

  it('refuses zero and malformed addresses', () => {
    const m = manifest();
    m.sepolia.contracts.outbox = `0x${'0'.repeat(40)}`;
    m.neutron.contracts.inbox = toBech32('neutron', new Uint8Array(20).fill(1)); // an account, not a contract
    m.neutron.contracts.outbox = toBech32('cosmos', new Uint8Array(32).fill(1));
    expect(() => parse(m)).toThrow(/sepolia\.contracts\.outbox: must not be the zero address/);
    expect(() => parse(m)).toThrow(/32 bytes/);
    expect(() => parse(m)).toThrow(/prefix/);
  });

  it('refuses a start height of 0 and a wrong version', () => {
    const m = manifest();
    m.neutron.start_height = 0;
    expect(() => parse(m)).toThrow(/start_height/);
    expect(() => parse({ ...manifest(), version: 1 })).toThrow(/version/);
  });

  // The same cases as the relayer's TestParseRejects (relayer/internal/deployments).
  it('refuses chain settings the relayer refuses', () => {
    const cases: [Record<string, unknown>, RegExp][] = [
      [{ bech32_prefix: 'fetch' }, /expected fetch/],
      [{ gas_price: '0.0' }, /out of range/],
      [{ gas_price: '-1' }, /decimal/],
      [{ gas_price: '1000000000001' }, /out of range/],
      [{ fee_denom: 'a b' }, /fee_denom/],
      [{ rpc: 'https://rpc.example' }, /both rpc and rest/],
      [{ rpc: 'http://a', rest: 'https://b' }, /rpc/],
    ];
    for (const [edit, want] of cases) {
      const m = manifest();
      Object.assign(m.neutron.chain, edit);
      expect(() => parse(m), JSON.stringify(edit)).toThrow(want);
    }
  });

  it('survives JSON unchanged, as the deployment API serves it to operators', () => {
    expect(JSON.parse(JSON.stringify(parse(manifest())))).toEqual(manifest());
  });
});

// The same cases as the relayer's TestGasPriceFee.
describe('gasFee', () => {
  it('rounds up and handles 6- and 18-decimal denoms', () => {
    expect(gasFee('0.01', 100n)).toBe(1n);
    expect(gasFee('0.01', 101n)).toBe(2n);
    expect(gasFee('0.0055', 1_000_000n)).toBe(5500n);
    expect(gasFee('1000000000', 10_000_000n)).toBe(10n ** 16n);
  });
});

describe('neutronBytes', () => {
  it('decodes 20- and 32-byte neutron addresses only', () => {
    expect(neutronBytes(toBech32('neutron', new Uint8Array(20).fill(9)), 'neutron')).toHaveLength(20);
    expect(() => neutronBytes(toBech32('neutron', new Uint8Array(16)), 'neutron')).toThrow(/16 bytes/);
    expect(() => neutronBytes('neutron1notbech32', 'neutron')).toThrow();
  });

  it('refuses a string longer than bech32 allows', () => {
    expect(neutronBytes(toBech32('neutron', new Uint8Array(32).fill(7)), 'neutron')).toHaveLength(32);
    expect(() => neutronBytes(toBech32('neutron', new Uint8Array(64), 200), 'neutron')).toThrow(/length|limit/i);
  });
});

it('uses the bundled deployment without a directory, and only for its own network', async () => {
  expect((await loadDeployment(null, 'testnet')).sepolia.chain_id).toBe(11155111);
  await expect(loadDeployment(null, 'devnet')).rejects.toThrow(/the bundled deployment: network is testnet, expected devnet/);
});

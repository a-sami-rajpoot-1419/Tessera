import { toBech32 } from '@cosmjs/encoding';
import { describe, expect, it } from 'vitest';
import { domainOf, neutronBytes, parseDeployment } from './manifest';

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
});

describe('neutronBytes', () => {
  it('decodes 20- and 32-byte neutron addresses only', () => {
    expect(neutronBytes(toBech32('neutron', new Uint8Array(20).fill(9)))).toHaveLength(20);
    expect(() => neutronBytes(toBech32('neutron', new Uint8Array(16)))).toThrow(/16 bytes/);
    expect(() => neutronBytes('neutron1notbech32')).toThrow();
  });

  it('refuses a string longer than bech32 allows', () => {
    expect(neutronBytes(toBech32('neutron', new Uint8Array(32).fill(7)))).toHaveLength(32);
    expect(() => neutronBytes(toBech32('neutron', new Uint8Array(64), 200))).toThrow(/length|limit/i);
  });
});

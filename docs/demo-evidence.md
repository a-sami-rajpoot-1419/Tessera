# Live testnet evidence

The public deployment on Sepolia and Fetch.ai's testnet, `dorado-1`, was created on 2026-12-23. This page records what ran on it that day, with the transactions. Addresses and checkpoints are in [`deployments/records/testnet-2026-12-23.json`](../deployments/records/testnet-2026-12-23.json). The source of all six Sepolia contracts is verified on [Etherscan](https://sepolia.etherscan.io/address/0xF86cA753d6de9E0Cd766e4920f2D3ac4Ee1f3f53#code).

On 2026-12-24 the contracts were deployed again, with a limit on the size of a header ([M-5](security-review.md)). The website and the operators use the new ones: [`deployments/records/testnet.json`](../deployments/records/testnet.json), source verified on [Etherscan](https://sepolia.etherscan.io/address/0xfda85343da41233c0b0a18dee30b60deb0e6bd1e#code). [What ran on them](#the-second-deployment) is below.

Both operators and the test user belong to the project. Times are block times, in UTC.

## Scenarios

| Scenario | Result | Transactions |
|---|---|---|
| Ethereum light client on `dorado-1` learns the next sync committee, then a newer finalized block | Accepted, with every signature check | [`11E90139…`](https://companion.fetch.ai/dorado-1/transactions/11E90139710E08F808314D27514BCE66D48FB25F522C0CA47B2CE70F0D62480C), [`E6633821…`](https://companion.fetch.ai/dorado-1/transactions/E663382155531BFEAB0C90FB9B4FC361B6EA2080F498D6D254D8083CD2851441) |
| Sepolia → Fetch.ai, 100 tUSDC with a fee of 1 | 99 minted to the recipient | lock [`0xd65d81cc…`](https://sepolia.etherscan.io/tx/0xd65d81ccd3cce7b7ae3e7de3fc565d11efbfde2db777a532b144887d9eb1656f), delivery [`55E8F0A8…`](https://companion.fetch.ai/dorado-1/transactions/55E8F0A8AE4C6026AF19041981E6BDCD227BAD15E236DB6CEDC4115A4290D203) |
| Fetch.ai → Sepolia, 40 tUSDC with a fee of 0.4 | 39.6 unlocked to the recipient | burn [`14EBA9A0…`](https://companion.fetch.ai/dorado-1/transactions/14EBA9A0155055870D69AC67094E5FA2C2B8B375C4E335175E005C6B0EA28FD8), delivery [`0x24e7cc37…`](https://sepolia.etherscan.io/tx/0x24e7cc37399ebd541cb0baa179a33bd3910251ff69d18d5698a85f9ebe9a2df0) |
| Header with one forged signature | Challenged in the next block. The adversary lost its 0.01 ETH bond: half burned, half to the challenger | forged header [`0xed3043e9…`](https://sepolia.etherscan.io/tx/0xed3043e9ffea42239bcd39a1f8646a158c68875d84db96ee0e3c5cca7039efa6), challenge [`0xe1159450…`](https://sepolia.etherscan.io/tx/0xe1159450892ca143fd4a3376b48e4803f5c9626d78d368b0b576f969fab5127a) |
| Challenge of a valid signature, sent from the adversary's wallet | Reverted with `SignatureValid`. The challenger paid 583,185 gas, and the header became final | header [`0xfa3a0d7e…`](https://sepolia.etherscan.io/tx/0xfa3a0d7e1c917c805688c03717a579533bf893f87a976f7280545f3b9c396d5c), challenge [`0x63c5b6ef…`](https://sepolia.etherscan.io/tx/0x63c5b6efc200baa20039f90a2c59b4b4c411c7ad39d448df2a3b6ddd6137b4e1), final [`0x2f9ed27b…`](https://sepolia.etherscan.io/tx/0x2f9ed27b55babda9411c1898ad4a2cb922e080980e6326c609acdd0967688cc3) |
| Self-delivery: Fetch.ai → Sepolia with no executor running | The user's own wallet delivered 10 tUSDC and kept the 0.1 fee | burn [`DB3CF389…`](https://companion.fetch.ai/dorado-1/transactions/DB3CF389DDB1656D82E3281D1B8B3BE61124D29B023B216E5266C83C801373DD), delivery [`0xde44ba0c…`](https://sepolia.etherscan.io/tx/0xde44ba0ccefaa4cfe7532ff269f1c06e5a60422784b340ac4cb02db5898e8fa3) |
| Fetch.ai → Sepolia, 5 tUSDC, with the operators in their server containers | 4.95 unlocked to the recipient | burn [`6AD94595…`](https://companion.fetch.ai/dorado-1/transactions/6AD9459507B44105FCDDC30CCEA717E13432C630071EC5771F3CA28B364E6EE8), delivery [`0xe84b7d35…`](https://sepolia.etherscan.io/tx/0xe84b7d35007434cc2fc58d1e91d08ab52d11ead4b68e7a9f3d0fe80215985998) |
| Sepolia → Fetch.ai, 50 tUSDC with a fee of 0.5, with the same containers | 49.5 minted to the recipient. Locked and wrapped supply were both 95 afterwards | lock [`0x30b56faa…`](https://sepolia.etherscan.io/tx/0x30b56faa801b1dcc025e00a7201f3547ebc8a14522778a5d2ecf57e8a2120b03), delivery [`BBEB43FF…`](https://companion.fetch.ai/dorado-1/transactions/BBEB43FFDF7C4628E00A3AA402BDD9EED85AF46B1916104127D2E5CA1831287C) |

## Time

| Direction | Transfers | Sent to delivered |
|---|---|---|
| Fetch.ai → Sepolia | 3 | 116 s, 117 s and 120 s, including the 60 s challenge window |
| Sepolia → Fetch.ai | 2 | 960 s and 1,177 s |

These are single observations. The [benchmark](../BENCHMARKS.md#latency-and-gas-on-the-public-testnets) measures more transfers. The Sepolia → Fetch.ai time is mostly Ethereum finality.

## Gas on Sepolia

Sepolia's current rules charge more than the rules the [benchmarks](../BENCHMARKS.md) use, mainly for writing new state.

| Operation | Gas used |
|---|---|
| `submitHeader`, 4 validators | 1,078,193 |
| `finalize` | 484,854 |
| `execute` | 539,487 to 637,431 |
| `challengeSignature`, forged signature | 742,000 |
| Creating `TendermintLightClient` with its `BondManager` | 35,753,552 |

## The second deployment

| Scenario | Result | Transactions |
|---|---|---|
| Header with one forged signature | Challenged two blocks later by operator B. The adversary lost its 0.01 ETH bond | forged header [`0x2da724b8…`](https://sepolia.etherscan.io/tx/0x2da724b8457abe1b820133353e49a5e9fb4c5844157558a4bc869950dcfca00c), challenge [`0xc8caf181…`](https://sepolia.etherscan.io/tx/0xc8caf181a519e33ce0e8effe0dea8f5d100b799008be1d5611e31861053ee38d) |
| Forged header with a vote time and a round no validator can sign | Challenged in the next block by operator A | forged header [`0x17595829…`](https://sepolia.etherscan.io/tx/0x17595829578b8434639427a18031881cc97ffc0c5f809208bfd2db6db6fdddf8), challenge [`0x51c055c9…`](https://sepolia.etherscan.io/tx/0x51c055c90d746fac97bdef5b8d8bb2c00fbacfbb60f31aa96fc14d53a112d424) |
| Header padded to 162,340 bytes, as a read-only call | Refused with `SubmissionTooLarge`. The same header unpadded, and padded to 114,340 bytes, was accepted | none: nothing was sent |
| 30 transfers Fetch.ai → Sepolia, 1 tUSDC each | All delivered. Times and gas are in the [benchmark](../BENCHMARKS.md#latency-and-gas-on-the-public-testnets) | first: burn [`745EDFE2…`](https://companion.fetch.ai/dorado-1/transactions/745EDFE2A46588087EB2E5C82FBA3603784FDCC74ABC8BD19FC2156A9541FDE9), delivery [`0x496f10d2…`](https://sepolia.etherscan.io/tx/0x496f10d2667eaac4ed711b010d3e5fa198123c4d76d0ed641c84680bf4f6afb6) |
| 30 transfers Sepolia → Fetch.ai, 1 tUSDC each, at the same time | All delivered | first: lock [`0x6d88d546…`](https://sepolia.etherscan.io/tx/0x6d88d546ba5239751e3b2b84554a1db4d3855adf4d20db023d953f8f96e49a15), delivery [`84AA76EE…`](https://companion.fetch.ai/dorado-1/transactions/84AA76EE3CEE1CB4F34A16D89748473E18481ADC6321504FB1931D97863AA915) |

## The hosted deployment

Since 2026-12-25 the relayers and the attacker's service run on Railway, and the website on Vercel. This ran on them that day, with nothing relaying from the author's computer:

| Scenario | Result | Transactions |
|---|---|---|
| Fetch.ai → Sepolia, 1 tUSDC | Delivered by operator B in 132 s | delivery [`0x82b280e0…`](https://sepolia.etherscan.io/tx/0x82b280e06c4938871b21748edb9ddc20636eb1b8cd3f65e5ba1280affd20ffb1) |
| Sepolia → Fetch.ai, 1 tUSDC | Delivered by operator B in 1,075 s | delivery [`2A5303CC…`](https://companion.fetch.ai/dorado-1/transactions/2A5303CCA6BAB7BDA09EEEB6109E6F1E398C544731DA86E13D0F74F85FFEBFA0) |
| "Forge a header", pressed on the website | Challenged 12 s later by operator B. The attacker lost its 0.01 ETH bond | forged header [`0xafa38077…`](https://sepolia.etherscan.io/tx/0xafa3807714262751913bea1697ae6c971f5761f558c0a576b2600b230e1bb12c), challenge [`0xe643b4b5…`](https://sepolia.etherscan.io/tx/0xe643b4b55875dd13495419f72d4c44d30a0196776e44c54e9e082a9a9de10998) |
| The Ethereum light client moves to the next sync committee | Accepted, signed by 481 of 512 members | [`29EB156B…`](https://companion.fetch.ai/dorado-1/transactions/29EB156BCF6CE2D5D47D3351C3692066057E0ACFCC0282E5D06EA1549F7F19AE) |

## Not run here

- A freeze and recovery of the live light client. It is covered by the local end-to-end run.
- Transfers by people outside the project.

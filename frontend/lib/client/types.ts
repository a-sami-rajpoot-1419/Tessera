// Response types of /api/v1, derived from the server functions so the two cannot drift.
// `import type` keeps the server modules out of the browser bundle.
import type { Json } from './api';
import type {
  ethLightClientState,
  headerList,
  networkOverview,
  relayerDetail,
  relayerList,
  slashList,
} from '@/lib/server/network';
import type { attackState } from '@/lib/server/attack';
import type { deliveryFor } from '@/lib/server/deliver';
import type { burnStatus, neutronAccount, simulateBurn } from '@/lib/server/neutron-tx';
import type { sepoliaAccount, transferById, transfersOf, tusdcOverview } from '@/lib/server/tusdc';

type Out<F extends (...a: never[]) => unknown> = Json<Awaited<ReturnType<F>>>;

export type NetworkOverview = Out<typeof networkOverview>;
export type EthLightClientState = Out<typeof ethLightClientState>;
export type RelayerSummary = Out<typeof relayerList>[number];
export type RelayerDetail = Out<typeof relayerDetail>;
export type Header = HeadersResponse['headers'][number];
export type Slash = SlashesResponse['slashes'][number];
export type TusdcOverview = Out<typeof tusdcOverview>;

export type RelayersResponse = { relayers: RelayerSummary[] };
export type HeadersResponse = Out<typeof headerList>;
export type SlashesResponse = Out<typeof slashList>;
export type AttackState = Out<typeof attackState>;
export type TransferDetail = Out<typeof transferById>;
export type TransfersResponse = Out<typeof transfersOf>;
export type TransferSummary = TransfersResponse['transfers'][number];
export type Delivery = Out<typeof deliveryFor>;
export type NeutronAccount = Out<typeof neutronAccount>;
export type BurnSimulation = Out<typeof simulateBurn>;
export type BurnStatus = Out<typeof burnStatus>;
export type SepoliaAccount = Out<typeof sepoliaAccount>;

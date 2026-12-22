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
import type { tusdcOverview } from '@/lib/server/tusdc';

type Out<F extends (...a: never[]) => unknown> = Json<Awaited<ReturnType<F>>>;

export type NetworkOverview = Out<typeof networkOverview>;
export type EthLightClientState = Out<typeof ethLightClientState>;
export type RelayerSummary = Out<typeof relayerList>[number];
export type RelayerDetail = Out<typeof relayerDetail>;
export type Header = Out<typeof headerList>[number];
export type Slash = Out<typeof slashList>[number];
export type TusdcOverview = Out<typeof tusdcOverview>;

export type RelayersResponse = { relayers: RelayerSummary[] };
export type HeadersResponse = { headers: Header[] };
export type SlashesResponse = { source: string; slashes: Slash[] };

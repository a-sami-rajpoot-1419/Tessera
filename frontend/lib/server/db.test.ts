import { createServer, type AddressInfo, type Server, type Socket } from 'node:net';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';

// A Postgres that accepts connections and then never answers a query, as a pooler that has
// lost the reply does: the socket stays open, so only a time limit of ours ends the wait.

const env = vi.hoisted(() => ({ databaseUrl: '', rateLimitSecret: 'test' }));
vi.mock('./env', () => ({ serverEnv: () => env }));

const CANCEL_REQUEST = 80877102;
const LOGIN = Buffer.from(
  '5200000008' + '00000000' + // AuthenticationOk
    '4b0000000c' + '0000000100000002' + // BackendKeyData
    '5a00000005' + '49', // ReadyForQuery, idle
  'hex',
);

let server: Server;
let sockets: Socket[];
let sessions: number;

beforeEach(async () => {
  sockets = [];
  sessions = 0;
  server = createServer((s) => {
    sockets.push(s);
    s.on('error', () => {}); // the client drops the connection: that is what is tested
    s.once('data', (first: Buffer) => {
      if (first.readInt32BE(4) === CANCEL_REQUEST) return;
      sessions++;
      s.write(LOGIN);
    });
  });
  await new Promise<void>((r) => server.listen(0, '127.0.0.1', r));
  env.databaseUrl = `postgres://web@127.0.0.1:${(server.address() as AddressInfo).port}/postgres`;
  vi.resetModules();
});

afterEach(async () => {
  const { sql } = await import('./db');
  await sql().end({ timeout: 0 });
  sockets.forEach((s) => s.destroy());
  await new Promise((r) => server.close(r));
});

const within = <T>(ms: number, p: Promise<T>) =>
  Promise.race([p, new Promise<'still waiting'>((r) => setTimeout(() => r('still waiting'), ms))]);

test('the rate limiter lets requests through when the database stops answering, and reconnects', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => {});
  const { hit } = await import('./ratelimit');
  // More than the pool holds: queued requests must not wait behind the dead connections.
  const first = await within(9_000, Promise.all(Array.from({ length: 12 }, () => hit('read', '192.0.2.1'))));
  expect(first).toEqual(Array(12).fill(null));
  const before = sessions;
  expect(await within(9_000, hit('read', '192.0.2.1'))).toBeNull();
  expect(sessions).toBeGreaterThan(before);
}, 25_000);

test('a query on a silent database ends as INDEX_UNAVAILABLE', async () => {
  const { query } = await import('./db');
  const err = await within(12_000, query((db) => db`select 1`).catch((e: unknown) => e));
  expect(err).toMatchObject({ code: 'INDEX_UNAVAILABLE' });
}, 15_000);

package store

import (
	"context"
	"encoding/hex"
	"math/big"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// relayerStore migrates a fresh database and returns a Store whose connections run as
// tessera_relayer, exactly the privileges the relayer has in production.
func relayerStore(t *testing.T) (*testEnv, *Store) {
	t.Helper()
	env := newEnv(t)
	env.migrate(t)
	s, err := New(context.Background(), env.open(t, "tessera_relayer"))
	require.NoError(t, err)
	return env, s
}

func h(b byte) Hash {
	var x Hash
	x[31] = b
	return x
}

func acct(n int, b byte) []byte {
	a := make([]byte, n)
	a[n-1] = b
	return a
}

var t0 = time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)

func sent(id byte, src, dst Chain, block uint64) MessageSent {
	return MessageSent{
		ID: h(id), SrcChain: src, DstChain: dst, SrcApp: h(0xa1), DstApp: h(0xb1),
		Nonce: uint64(id), Payload: []byte{1, 2, 3},
		Transfer: &Transfer{Sender: acct(20, 1), Recipient: acct(32, 2), Amount: big.NewInt(1000), Fee: big.NewInt(10)},
		Tx:       h(0xee), Block: block, BlockTime: t0,
	}
}

func TestRecordingIsIdempotentAndRefusesConflicts(t *testing.T) {
	_, s := relayerStore(t)
	ctx := context.Background()

	m := sent(1, Sepolia, Neutron, 100)
	ok, err := s.RecordMessageSent(ctx, m)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = s.RecordMessageSent(ctx, m)
	require.NoError(t, err)
	require.False(t, ok, "the same event twice changes nothing")

	changed := m
	changed.Transfer = &Transfer{Sender: acct(20, 1), Recipient: acct(32, 2), Amount: big.NewInt(1000), Fee: big.NewInt(9)}
	_, err = s.RecordMessageSent(ctx, changed)
	require.ErrorIs(t, err, ErrConflict)

	other := sent(2, Sepolia, Neutron, 100)
	other.Nonce = m.Nonce // a second ID for the same (chain, app, nonce)
	_, err = s.RecordMessageSent(ctx, other)
	require.ErrorIs(t, err, ErrConflict)

	x := ExecutionHeader{BlockNumber: 100, StateRoot: h(7), Tx: h(8), Block: 5, BlockTime: t0}
	ok, err = s.RecordExecutionHeader(ctx, x)
	require.NoError(t, err)
	require.True(t, ok)
	x.Tx = h(9) // a second proof of the same block is a no-op...
	ok, err = s.RecordExecutionHeader(ctx, x)
	require.NoError(t, err)
	require.False(t, ok)
	x.StateRoot = h(6) // ...but a different root for it means a fork was accepted.
	_, err = s.RecordExecutionHeader(ctx, x)
	require.ErrorIs(t, err, ErrConflict)

	u := EthUpdate{Tx: h(3), EventIndex: 0, Block: 9, BlockTime: t0, FinalizedSlot: 640, Participants: 400, Rotated: false, Submitter: acct(20, 3)}
	ok, err = s.RecordEthUpdate(ctx, u)
	require.NoError(t, err)
	require.True(t, ok)
	u.Participants = 401
	_, err = s.RecordEthUpdate(ctx, u)
	require.ErrorIs(t, err, ErrConflict)

	b := BondEvent{Tx: h(4), LogIndex: 1, Block: 3, BlockTime: t0, Relayer: acct(20, 4), Kind: BondDeposited, Amount: big.NewInt(1e16)}
	ok, err = s.RecordBondEvent(ctx, b)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = s.RecordBondEvent(ctx, b)
	require.NoError(t, err)
	require.False(t, ok)
}

func TestInvalidValuesAreRefused(t *testing.T) {
	_, s := relayerStore(t)
	ctx := context.Background()
	bad := map[string]MessageSent{}
	add := func(name string, f func(m *MessageSent)) {
		m := sent(1, Sepolia, Neutron, 100)
		f(&m)
		bad[name] = m
	}
	add("same source and destination", func(m *MessageSent) { m.DstChain = Sepolia })
	add("unknown chain", func(m *MessageSent) { m.SrcChain = "solana" })
	add("payload over 1024 bytes", func(m *MessageSent) { m.Payload = make([]byte, 1025) })
	add("fee above 1%", func(m *MessageSent) { m.Transfer.Fee = big.NewInt(11) })
	add("zero amount", func(m *MessageSent) { m.Transfer.Amount = big.NewInt(0); m.Transfer.Fee = big.NewInt(0) })
	add("amount of 2^128", func(m *MessageSent) { m.Transfer.Amount = new(big.Int).Lsh(big.NewInt(1), 128) })
	add("negative fee", func(m *MessageSent) { m.Transfer.Fee = big.NewInt(-1) })
	add("21-byte recipient", func(m *MessageSent) { m.Transfer.Recipient = acct(21, 1) })
	add("missing recipient", func(m *MessageSent) { m.Transfer.Recipient = nil })
	add("block time in the future", func(m *MessageSent) { m.BlockTime = time.Now().Add(time.Hour) })
	add("block time before Ethereum", func(m *MessageSent) { m.BlockTime = time.Date(2010, 1, 1, 0, 0, 0, 0, time.UTC) })
	add("block beyond bigint", func(m *MessageSent) { m.Block = 1 << 63 })
	for name, m := range bad {
		_, err := s.RecordMessageSent(ctx, m)
		require.ErrorIs(t, err, ErrInvalidArgument, name)
	}

	_, err := s.RecordEthUpdate(ctx, EthUpdate{Tx: h(1), Block: 1, BlockTime: t0, FinalizedSlot: 1, Participants: 341, Submitter: acct(20, 1)})
	require.ErrorIs(t, err, ErrInvalidArgument, "fewer than 342 signers cannot have passed the light client")
	_, err = s.RecordBondEvent(ctx, BondEvent{Tx: h(1), Block: 1, BlockTime: t0, Relayer: acct(20, 1), Kind: BondSlashed, Amount: big.NewInt(1)})
	require.ErrorIs(t, err, ErrInvalidArgument, "a slash names its challenger and burn")
	_, err = s.RecordBondEvent(ctx, BondEvent{Tx: h(1), Block: 1, BlockTime: t0, Relayer: acct(20, 1), Kind: "stolen", Amount: big.NewInt(1)})
	require.ErrorIs(t, err, ErrInvalidArgument)

	for name, hb := range map[string]Heartbeat{
		"operator with a space": {Operator: "op a", Roles: []string{"watcher"}, Version: "1.0.0", StartedAt: t0},
		"operator injection":    {Operator: "a'; drop table x; --", Roles: []string{"watcher"}, Version: "1.0.0", StartedAt: t0},
		"unknown role":          {Operator: "op-a", Roles: []string{"admin"}, Version: "1.0.0", StartedAt: t0},
		"no roles":              {Operator: "op-a", Roles: []string{}, Version: "1.0.0", StartedAt: t0},
		"version with a space":  {Operator: "op-a", Roles: []string{"watcher"}, Version: "1 0", StartedAt: t0},
		"started in the future": {Operator: "op-a", Roles: []string{"watcher"}, Version: "1.0.0", StartedAt: time.Now().Add(time.Hour)},
		"32-byte evm address":   {Operator: "op-a", EVMAddress: acct(32, 1), Roles: []string{"watcher"}, Version: "1.0.0", StartedAt: t0},
	} {
		require.ErrorIs(t, s.Heartbeat(ctx, hb), ErrInvalidArgument, name)
	}

	_, err = s.PendingMessages(ctx, Sepolia, Position{}, MaxPage+1)
	require.ErrorIs(t, err, ErrInvalidArgument)
	_, err = s.PendingHeaders(ctx, 0)
	require.ErrorIs(t, err, ErrInvalidArgument)
	require.ErrorIs(t, s.AdvanceCursor(ctx, Sepolia, "Bad Stream", 1), ErrInvalidArgument)
}

func TestHeaderLifecycle(t *testing.T) {
	_, s := relayerStore(t)
	ctx := context.Background()
	sub := HeaderSubmitted{PendingID: h(1), Height: 51, TrustedHeight: 50, Submitter: acct(20, 1),
		HeaderHash: h(2), AppHash: h(3), Deadline: t0.Add(time.Minute), Tx: h(4), Block: 10, BlockTime: t0}

	resolve := HeaderResolved{PendingID: h(1), Status: HeaderFinalized, Tx: h(5), Block: 15, BlockTime: t0.Add(2 * time.Minute)}
	_, err := s.RecordHeaderResolved(ctx, resolve)
	require.ErrorIs(t, err, ErrInvalidTransition, "an unknown header cannot be resolved")

	ok, err := s.RecordHeaderSubmitted(ctx, sub)
	require.NoError(t, err)
	require.True(t, ok)
	bad := sub
	bad.PendingID, bad.TrustedHeight = h(9), 51
	_, err = s.RecordHeaderSubmitted(ctx, bad)
	require.ErrorIs(t, err, ErrInvalidArgument, "the trusted height is below the new one")

	pending, err := s.PendingHeaders(ctx, 10)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	require.Equal(t, sub.PendingID, pending[0].PendingID)
	require.Equal(t, uint64(51), pending[0].Height)

	early := resolve
	early.Block = 9
	_, err = s.RecordHeaderResolved(ctx, early)
	require.ErrorIs(t, err, ErrInvalidArgument, "resolution before submission")
	rejectedAnon := resolve
	rejectedAnon.Status = HeaderRejected
	_, err = s.RecordHeaderResolved(ctx, rejectedAnon)
	require.ErrorIs(t, err, ErrInvalidArgument, "a rejection names its challenger")
	weird := resolve
	weird.Status = "pending"
	_, err = s.RecordHeaderResolved(ctx, weird)
	require.ErrorIs(t, err, ErrInvalidArgument)

	ok, err = s.RecordHeaderResolved(ctx, resolve)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = s.RecordHeaderResolved(ctx, resolve)
	require.NoError(t, err)
	require.False(t, ok, "the same resolution twice changes nothing")
	idx := int32(3)
	other := HeaderResolved{PendingID: h(1), Status: HeaderRejected, Challenger: acct(20, 7), ChallengedIndex: &idx,
		Tx: h(6), Block: 16, BlockTime: t0.Add(3 * time.Minute)}
	_, err = s.RecordHeaderResolved(ctx, other)
	require.ErrorIs(t, err, ErrInvalidTransition, "a finalized header cannot be rejected later")

	pending, err = s.PendingHeaders(ctx, 10)
	require.NoError(t, err)
	require.Empty(t, pending)
}

func TestCursorsMoveForwardAtomically(t *testing.T) {
	env, s := relayerStore(t)
	ctx := context.Background()
	_, ok, err := s.Cursor(ctx, Sepolia, "events")
	require.NoError(t, err)
	require.False(t, ok)

	require.NoError(t, s.AdvanceCursor(ctx, Sepolia, "events", 10))
	require.NoError(t, s.AdvanceCursor(ctx, Sepolia, "events", 10), "re-processing the same block is fine")
	require.ErrorIs(t, s.AdvanceCursor(ctx, Sepolia, "events", 9), ErrCursorRegression)
	b, ok, err := s.Cursor(ctx, Sepolia, "events")
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, uint64(10), b)
	_, ok, err = s.Cursor(ctx, Neutron, "events")
	require.NoError(t, err)
	require.False(t, ok, "each chain has its own cursor")

	// A block range whose processing fails leaves neither its records nor its cursor.
	err = s.InTx(ctx, func(w Writer) error {
		if _, err := w.RecordMessageSent(ctx, sent(1, Sepolia, Neutron, 11)); err != nil {
			return err
		}
		if err := w.AdvanceCursor(ctx, Sepolia, "events", 11); err != nil {
			return err
		}
		_, err := w.RecordMessageSent(ctx, sent(2, Sepolia, Sepolia, 11)) // invalid route
		return err
	})
	require.ErrorIs(t, err, ErrInvalidArgument)
	b, _, err = s.Cursor(ctx, Sepolia, "events")
	require.NoError(t, err)
	require.Equal(t, uint64(10), b)
	var n int
	require.NoError(t, env.Super.QueryRow(ctx, "select count(*) from tessera.messages").Scan(&n))
	require.Zero(t, n)
}

func TestHeartbeatUsesTheDatabaseClock(t *testing.T) {
	env, s := relayerStore(t)
	ctx := context.Background()
	hb := Heartbeat{Operator: "operator-a", EVMAddress: acct(20, 1), NeutronAddress: acct(20, 2),
		Roles: []string{"watcher", "executor"}, Version: "2.0.0-dev", StartedAt: t0}
	require.NoError(t, s.Heartbeat(ctx, hb))
	require.NoError(t, s.Heartbeat(ctx, hb))
	var roles []string
	var seen time.Time
	require.NoError(t, env.Super.QueryRow(ctx, "select roles, last_seen_at from public.relayers where operator = 'operator-a'").Scan(&roles, &seen))
	require.Equal(t, hb.Roles, roles)
	require.WithinDuration(t, time.Now(), seen, time.Minute)
}

func TestStageAndLatencyComeFromChainData(t *testing.T) {
	env, s := relayerStore(t)
	ctx := context.Background()
	stage := func(id Hash) (string, *float64) {
		var st string
		var lat *float64
		require.NoError(t, env.open(t, "anon").QueryRow(ctx,
			"select stage, latency_seconds from public.messages where id = $1", "0x"+hexOf(id)).Scan(&st, &lat))
		return st, lat
	}

	toNeutron := sent(1, Sepolia, Neutron, 100)
	toSepolia := sent(2, Neutron, Sepolia, 50)
	for _, m := range []MessageSent{toNeutron, toSepolia} {
		_, err := s.RecordMessageSent(ctx, m)
		require.NoError(t, err)
	}
	st, lat := stage(toNeutron.ID)
	require.Equal(t, "sent", st)
	require.Nil(t, lat)

	// Sepolia → Neutron: provable once a block at or after the send block is proven.
	_, err := s.RecordExecutionHeader(ctx, ExecutionHeader{BlockNumber: 99, StateRoot: h(1), Tx: h(1), Block: 1, BlockTime: t0})
	require.NoError(t, err)
	st, _ = stage(toNeutron.ID)
	require.Equal(t, "sent", st)
	_, err = s.RecordExecutionHeader(ctx, ExecutionHeader{BlockNumber: 100, StateRoot: h(1), Tx: h(1), Block: 1, BlockTime: t0})
	require.NoError(t, err)
	st, _ = stage(toNeutron.ID)
	require.Equal(t, "provable", st)

	// Neutron → Sepolia: provable once a header above the send height is finalized.
	header := func(id byte, height uint64, finalize bool) {
		_, err := s.RecordHeaderSubmitted(ctx, HeaderSubmitted{PendingID: h(id), Height: height, TrustedHeight: 1,
			Submitter: acct(20, 1), HeaderHash: h(id), AppHash: h(id), Deadline: t0.Add(time.Minute),
			Tx: h(id), Block: 1, BlockTime: t0})
		require.NoError(t, err)
		if finalize {
			_, err = s.RecordHeaderResolved(ctx, HeaderResolved{PendingID: h(id), Status: HeaderFinalized,
				Tx: h(id), Block: 2, BlockTime: t0.Add(time.Minute)})
			require.NoError(t, err)
		}
	}
	header(10, 50, true)
	header(11, 51, false)
	st, _ = stage(toSepolia.ID)
	require.Equal(t, "sent", st, "a header at the send height, or a pending one, does not prove it")
	header(12, 51, true)
	st, _ = stage(toSepolia.ID)
	require.Equal(t, "provable", st)

	// A client recovery drops every earlier header, whatever its height: nothing is provable
	// until a header above the send height is finalized again.
	superseded := func(id byte) (v bool) {
		require.NoError(t, env.open(t, "anon").QueryRow(ctx,
			"select superseded from public.tm_headers where pending_id = $1", "0x"+hexOf(h(id))).Scan(&v))
		return v
	}
	require.False(t, superseded(12))
	rec := ClientRecovered{Tx: h(30), LogIndex: 4, Block: 5, BlockTime: t0.Add(2 * time.Minute), Height: 50, AppHash: h(30)}
	ok, err := s.RecordClientRecovered(ctx, rec)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = s.RecordClientRecovered(ctx, rec)
	require.NoError(t, err)
	require.False(t, ok, "recording the same event again is a no-op")
	changed := rec
	changed.Height++
	_, err = s.RecordClientRecovered(ctx, changed)
	require.ErrorIs(t, err, ErrConflict)
	st, _ = stage(toSepolia.ID)
	require.Equal(t, "sent", st)
	require.True(t, superseded(11), "pending at the recovery")
	require.True(t, superseded(12), "finalized before the recovery")

	// The state a client restarts from proves the messages below its height.
	_, err = s.RecordClientRecovered(ctx, ClientRecovered{Tx: h(31), Block: 6, BlockTime: t0.Add(3 * time.Minute), Height: 51, AppHash: h(31)})
	require.NoError(t, err)
	st, _ = stage(toSepolia.ID)
	require.Equal(t, "provable", st)
	_, err = s.RecordClientRecovered(ctx, ClientRecovered{Tx: h(32), Block: 7, BlockTime: t0.Add(4 * time.Minute), Height: 50, AppHash: h(32)})
	require.NoError(t, err)
	st, _ = stage(toSepolia.ID)
	require.Equal(t, "sent", st)
	_, err = s.RecordHeaderSubmitted(ctx, HeaderSubmitted{PendingID: h(33), Height: 51, TrustedHeight: 50,
		Submitter: acct(20, 1), HeaderHash: h(33), AppHash: h(33), Deadline: t0.Add(5 * time.Minute),
		Tx: h(33), Block: 7, BlockTime: t0.Add(4 * time.Minute)})
	require.NoError(t, err)
	_, err = s.RecordHeaderResolved(ctx, HeaderResolved{PendingID: h(33), Status: HeaderFinalized,
		Tx: h(34), Block: 8, BlockTime: t0.Add(5 * time.Minute)})
	require.NoError(t, err)
	require.False(t, superseded(33))
	st, _ = stage(toSepolia.ID)
	require.Equal(t, "provable", st)

	// Executions may be indexed before their sends; an execution on the wrong chain is refused.
	_, err = s.RecordMessageExecuted(ctx, MessageExecuted{ID: toSepolia.ID, Chain: Neutron, Tx: h(20), Block: 7,
		BlockTime: t0, Executor: acct(20, 9)})
	require.ErrorIs(t, err, ErrInvalidArgument)
	_, err = s.RecordMessageExecuted(ctx, MessageExecuted{ID: toSepolia.ID, Chain: Sepolia, Tx: h(20), Block: 7,
		BlockTime: t0.Add(90 * time.Second), Executor: acct(20, 9)})
	require.NoError(t, err)
	st, lat = stage(toSepolia.ID)
	require.Equal(t, "executed", st)
	require.NotNil(t, lat)
	require.InDelta(t, 90, *lat, 0.001)

	early := MessageExecuted{ID: h(77), Chain: Neutron, Tx: h(21), Block: 8, BlockTime: t0, Executor: acct(32, 9)}
	ok, err = s.RecordMessageExecuted(ctx, early)
	require.NoError(t, err)
	require.True(t, ok)
	late := sent(77, Sepolia, Neutron, 101)
	late.Nonce = 77
	_, err = s.RecordMessageSent(ctx, late)
	require.NoError(t, err)
	st, _ = stage(h(77))
	require.Equal(t, "executed", st)

	pending, err := s.PendingMessages(ctx, Sepolia, Position{}, 10)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	require.Equal(t, toNeutron.ID, pending[0].ID)
	require.Equal(t, uint64(1), pending[0].Nonce)
	require.Equal(t, int64(10), pending[0].Fee.Int64())
}

func TestPendingMessagesReadsPastAFullPage(t *testing.T) {
	_, s := relayerStore(t)
	ctx := context.Background()
	// Two share a block, so the ID has to break the tie.
	for id, block := range map[byte]uint64{1: 10, 2: 10, 3: 11, 4: 12} {
		_, err := s.RecordMessageSent(ctx, sent(id, Sepolia, Neutron, block))
		require.NoError(t, err)
	}
	var got []Hash
	after := Position{Block: 10}
	for {
		page, err := s.PendingMessages(ctx, Sepolia, after, 1)
		require.NoError(t, err)
		if len(page) == 0 {
			break
		}
		got = append(got, page[0].ID)
		after = Position{Block: page[0].SentBlock, ID: page[0].ID}
	}
	require.Equal(t, []Hash{h(1), h(2), h(3), h(4)}, got)

	later, err := s.PendingMessages(ctx, Sepolia, Position{Block: 11}, 10)
	require.NoError(t, err)
	require.Len(t, later, 2, "messages of an earlier deployment are left out")
}

func TestPublicViewsAreReadOnlyAndHidePrivateData(t *testing.T) {
	env, s := relayerStore(t)
	ctx := context.Background()
	_, err := s.RecordMessageSent(ctx, sent(1, Sepolia, Neutron, 100))
	require.NoError(t, err)
	require.NoError(t, s.AdvanceCursor(ctx, Sepolia, "events", 1))

	for _, role := range []string{"anon", "authenticated"} {
		p := env.open(t, role)
		var id, amount string
		require.NoError(t, p.QueryRow(ctx, "select id, amount from public.messages").Scan(&id, &amount))
		require.Equal(t, "0x"+hexOf(h(1)), id)
		require.Equal(t, "1000", amount, "integers are decimal text, safe from JSON rounding")
		for _, q := range []string{
			"update public.messages set fee = '0'",
			"delete from public.messages",
			"insert into public.relayers (operator) values ('x')",
			"select * from tessera.cursors",
			"select * from tessera_admin.migrations",
			"select tessera_api.get_cursor('sepolia', 'events')",
			"select tessera_api.advance_cursor('sepolia', 'events', 99)",
			"update tessera.messages set fee = 0",
		} {
			err := denied(ctx, p, q)
			// Join views and computed columns are not updatable at all (55000, 0A000); every
			// other write is a privilege error. The updatable case is checked below.
			require.Contains(t, []string{insufficientPrivilege, "55000", "0A000"}, pgCode(err), "%s: %s: %v", role, q, err)
		}
		err := denied(ctx, p, "update public.relayers set version = 'x'")
		require.Equal(t, insufficientPrivilege, pgCode(err), "%s: an updatable view is refused by privilege: %v", role, err)
	}
}

func TestRelayerCannotTouchTablesDirectly(t *testing.T) {
	env, _ := relayerStore(t)
	ctx := context.Background()
	p := env.open(t, "tessera_relayer")
	for _, q := range []string{
		"select * from tessera.messages",
		"insert into tessera.cursors (chain, stream, block) values ('sepolia', 'x', 1)",
		"update tessera.cursors set block = 0",
		"delete from tessera.messages",
		"truncate tessera.messages",
		"select * from public.messages",
		"select * from tessera_admin.migrations",
		"create table public.x (a int)",
		"create function tessera_api.f() returns int language sql as 'select 1'",
		"drop function tessera_api.get_cursor(text, text)",
		"select tessera.check_block_time(now())",
		"call tessera_admin.seal_api()",
	} {
		err := denied(ctx, p, q)
		require.Equal(t, insufficientPrivilege, pgCode(err), "%s: %v", q, err)
	}
}

// denied runs q in a transaction that is always rolled back.
func denied(ctx context.Context, p *pgxpool.Pool, q string) error {
	return pgx.BeginFunc(ctx, p, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, q)
		if err == nil {
			return errSucceeded
		}
		return err
	})
}

type sentinel string

func (s sentinel) Error() string { return string(s) }

const errSucceeded = sentinel("statement unexpectedly succeeded")

func TestNewRefusesAnOlderSchema(t *testing.T) {
	env, _ := relayerStore(t)
	ctx := context.Background()
	latest, err := LatestVersion()
	require.NoError(t, err)
	_, err = env.Super.Exec(ctx, "delete from tessera_admin.migrations where version = $1", latest)
	require.NoError(t, err)
	_, err = New(ctx, env.open(t, "tessera_relayer"))
	require.ErrorIs(t, err, ErrSchemaBehind)

	_, err = env.Super.Exec(ctx, "insert into tessera_admin.migrations (version, checksum) values ('9999_future', 'x')")
	require.NoError(t, err)
	_, err = New(ctx, env.open(t, "tessera_relayer"))
	require.NoError(t, err, "a newer schema is accepted during a rolling deploy")
}

func TestBenchmarkRunsAreValidated(t *testing.T) {
	_, s := relayerStore(t)
	ctx := context.Background()
	sha := "0123456789abcdef0123456789abcdef01234567"
	id, err := s.RecordBenchmarkRun(ctx, BenchmarkRun{Kind: "latency", Network: "devnet", CommitSHA: sha, StartedAt: t0,
		Params: map[string]any{"n": 30}, RawPath: "benchmarks/data/2026-12-22/latency.csv"})
	require.NoError(t, err)
	require.Len(t, id, 36)
	for name, b := range map[string]BenchmarkRun{
		"short sha":      {Kind: "latency", Network: "devnet", CommitSHA: "abc", StartedAt: t0},
		"path traversal": {Kind: "latency", Network: "devnet", CommitSHA: sha, StartedAt: t0, RawPath: "benchmarks/data/../../etc/passwd"},
		"outside data":   {Kind: "latency", Network: "devnet", CommitSHA: sha, StartedAt: t0, RawPath: "/etc/passwd"},
		"bad kind":       {Kind: "Latency Run", Network: "devnet", CommitSHA: sha, StartedAt: t0},
	} {
		_, err := s.RecordBenchmarkRun(ctx, b)
		require.ErrorIs(t, err, ErrInvalidArgument, name)
	}
}

func hexOf(x Hash) string { return hex.EncodeToString(x[:]) }

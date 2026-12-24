package store

import (
	"context"
	"fmt"
	"math"
	"math/big"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Chain names a chain in the index (the domain tessera.chain_name).
type Chain string

const (
	Sepolia Chain = "sepolia"
	Neutron Chain = "neutron"
)

// Hash is a 32-byte value: message ID, app address, tx hash or root.
type Hash [32]byte

// Header resolutions (SPEC §6.6).
const (
	HeaderFinalized    = "finalized"
	HeaderRejected     = "rejected"
	HeaderDiscarded    = "discarded"
	HeaderMisbehaviour = "misbehaviour"
)

// querier is what both a pool and a transaction offer.
type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Writer calls the tessera_api functions. Every write goes through one of them; the
// relayer's role has no table privileges (migrations/0004_access.sql).
type Writer struct{ q querier }

// Store is the relayer's handle on the index.
type Store struct {
	Writer
	pool *pgxpool.Pool
}

// New wraps a pool connected as tessera_relayer and refuses a schema older than the one
// this binary was built for. A newer schema is accepted: migrations are additive, so a
// relayer keeps working while a rolling deploy replaces it.
func New(ctx context.Context, pool *pgxpool.Pool) (*Store, error) {
	want, err := LatestVersion()
	if err != nil {
		return nil, err
	}
	var have *string
	if err := pool.QueryRow(ctx, "select tessera_api.schema_version()").Scan(&have); err != nil {
		return nil, mapErr("read schema version", err)
	}
	if have == nil || *have < want {
		got := "none"
		if have != nil {
			got = *have
		}
		return nil, fmt.Errorf("%w: database has %s, this binary needs %s (run `tessera migrate`)", ErrSchemaBehind, got, want)
	}
	return &Store{Writer: Writer{q: pool}, pool: pool}, nil
}

// InTx runs fn in one transaction. Record a block range and advance its cursor inside
// one call, so a crash leaves both or neither.
func (s *Store) InTx(ctx context.Context, fn func(w Writer) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return fn(Writer{q: tx}) })
}

// Transfer is a decoded tUSDC payload (SPEC §8.2) and the account that sent it.
type Transfer struct {
	Sender    []byte // nil when the source event does not name one
	Recipient []byte
	Amount    *big.Int
	Fee       *big.Int
}

// MessageSent is an Outbox event (SPEC §4).
type MessageSent struct {
	ID        Hash
	SrcChain  Chain
	DstChain  Chain
	SrcApp    Hash
	DstApp    Hash
	Nonce     uint64
	Payload   []byte
	Transfer  *Transfer // nil for apps other than tUSDC
	Tx        Hash
	Block     uint64
	BlockTime time.Time
}

// RecordMessageSent stores a sent message. It returns false if the same event was
// already recorded, and ErrConflict if the ID is recorded with different data.
func (w Writer) RecordMessageSent(ctx context.Context, m MessageSent) (bool, error) {
	block, err := height("block", m.Block)
	if err != nil {
		return false, err
	}
	var sender, recipient []byte
	var amount, fee pgtype.Numeric
	if t := m.Transfer; t != nil {
		if t.Amount == nil || t.Fee == nil {
			return false, fmt.Errorf("%w: transfer amount and fee are required", ErrInvalidArgument)
		}
		sender, recipient = t.Sender, t.Recipient
		amount, fee = numeric(t.Amount), numeric(t.Fee)
	}
	payload := m.Payload
	if payload == nil {
		payload = []byte{}
	}
	var inserted bool
	err = w.q.QueryRow(ctx, `select tessera_api.record_message_sent($1, $2, $3, $4, $5, $6, $7,
		$8, $9, $10, $11, $12, $13, $14)`,
		m.ID[:], string(m.SrcChain), string(m.DstChain), m.SrcApp[:], m.DstApp[:],
		numeric(new(big.Int).SetUint64(m.Nonce)), payload, sender, recipient, amount, fee,
		m.Tx[:], block, m.BlockTime).Scan(&inserted)
	return inserted, mapErr("record message sent", err)
}

// MessageExecuted is an Inbox event on the destination chain.
type MessageExecuted struct {
	ID        Hash
	Chain     Chain
	Tx        Hash
	Block     uint64
	BlockTime time.Time
	Executor  []byte
}

// RecordMessageExecuted stores an execution. It may arrive before the send is indexed.
func (w Writer) RecordMessageExecuted(ctx context.Context, e MessageExecuted) (bool, error) {
	block, err := height("block", e.Block)
	if err != nil {
		return false, err
	}
	var inserted bool
	err = w.q.QueryRow(ctx, "select tessera_api.record_message_executed($1, $2, $3, $4, $5, $6)",
		e.ID[:], string(e.Chain), e.Tx[:], block, e.BlockTime, e.Executor).Scan(&inserted)
	return inserted, mapErr("record message executed", err)
}

// HeaderSubmitted is a TendermintLightClient HeaderSubmitted event (SPEC §6.2).
type HeaderSubmitted struct {
	PendingID     Hash
	Height        uint64
	TrustedHeight uint64
	Submitter     []byte
	HeaderHash    Hash
	AppHash       Hash
	Deadline      time.Time
	Tx            Hash
	Block         uint64
	BlockTime     time.Time
}

func (w Writer) RecordHeaderSubmitted(ctx context.Context, h HeaderSubmitted) (bool, error) {
	ints, err := heights(map[string]uint64{"height": h.Height, "trusted height": h.TrustedHeight, "block": h.Block})
	if err != nil {
		return false, err
	}
	var inserted bool
	err = w.q.QueryRow(ctx, `select tessera_api.record_header_submitted($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		h.PendingID[:], ints["height"], ints["trusted height"], h.Submitter, h.HeaderHash[:], h.AppHash[:],
		h.Deadline, h.Tx[:], ints["block"], h.BlockTime).Scan(&inserted)
	return inserted, mapErr("record header submitted", err)
}

// HeaderResolved is HeaderFinalized, HeaderRejected, HeaderDiscarded or Misbehaviour.
type HeaderResolved struct {
	PendingID       Hash
	Status          string
	Challenger      []byte // rejected only
	ChallengedIndex *int32 // rejected only
	Tx              Hash
	Block           uint64
	BlockTime       time.Time
}

// RecordHeaderResolved moves a pending header to its final state. Resolving an unknown
// header, or one already resolved differently, returns ErrInvalidTransition.
func (w Writer) RecordHeaderResolved(ctx context.Context, r HeaderResolved) (bool, error) {
	block, err := height("block", r.Block)
	if err != nil {
		return false, err
	}
	var changed bool
	err = w.q.QueryRow(ctx, "select tessera_api.record_header_resolved($1, $2, $3, $4, $5, $6, $7)",
		r.PendingID[:], r.Status, r.Challenger, r.ChallengedIndex, r.Tx[:], block, r.BlockTime).Scan(&changed)
	return changed, mapErr("record header resolved", err)
}

// ClientRecovered is a TendermintLightClient Recovered event (SPEC §10): the state the
// client starts from, at deployment and after each recovery. Earlier headers no longer count.
type ClientRecovered struct {
	Tx        Hash
	LogIndex  int32
	Block     uint64
	BlockTime time.Time
	Height    uint64
	AppHash   Hash
}

func (w Writer) RecordClientRecovered(ctx context.Context, r ClientRecovered) (bool, error) {
	ints, err := heights(map[string]uint64{"block": r.Block, "height": r.Height})
	if err != nil {
		return false, err
	}
	var inserted bool
	err = w.q.QueryRow(ctx, "select tessera_api.record_tm_recovery($1, $2, $3, $4, $5, $6)",
		r.Tx[:], r.LogIndex, ints["block"], r.BlockTime, ints["height"], r.AppHash[:]).Scan(&inserted)
	return inserted, mapErr("record client recovery", err)
}

// EthUpdate is an eth-light-client update on Neutron (SPEC §7.1).
type EthUpdate struct {
	Tx            Hash
	EventIndex    int32
	Block         uint64
	BlockTime     time.Time
	FinalizedSlot uint64
	Participants  int16
	Rotated       bool
	Submitter     []byte
}

func (w Writer) RecordEthUpdate(ctx context.Context, u EthUpdate) (bool, error) {
	ints, err := heights(map[string]uint64{"block": u.Block, "finalized slot": u.FinalizedSlot})
	if err != nil {
		return false, err
	}
	var inserted bool
	err = w.q.QueryRow(ctx, "select tessera_api.record_eth_update($1, $2, $3, $4, $5, $6, $7, $8)",
		u.Tx[:], u.EventIndex, ints["block"], u.BlockTime, ints["finalized slot"], u.Participants,
		u.Rotated, u.Submitter).Scan(&inserted)
	return inserted, mapErr("record eth update", err)
}

// ExecutionHeader is a ProveExecutionHeader on Neutron.
type ExecutionHeader struct {
	BlockNumber uint64
	StateRoot   Hash
	Tx          Hash
	Block       uint64
	BlockTime   time.Time
}

// RecordExecutionHeader returns ErrConflict if the block already has a different state
// root: that would mean the light client accepted two forks.
func (w Writer) RecordExecutionHeader(ctx context.Context, x ExecutionHeader) (bool, error) {
	ints, err := heights(map[string]uint64{"block number": x.BlockNumber, "block": x.Block})
	if err != nil {
		return false, err
	}
	var inserted bool
	err = w.q.QueryRow(ctx, "select tessera_api.record_execution_header($1, $2, $3, $4, $5)",
		ints["block number"], x.StateRoot[:], x.Tx[:], ints["block"], x.BlockTime).Scan(&inserted)
	return inserted, mapErr("record execution header", err)
}

// Bond event kinds (BondManager events).
const (
	BondDeposited           = "deposited"
	BondWithdrawalRequested = "withdrawal_requested"
	BondWithdrawalCancelled = "withdrawal_cancelled"
	BondWithdrawn           = "withdrawn"
	BondLocked              = "locked"
	BondUnlocked            = "unlocked"
	BondSlashed             = "slashed"
)

// BondEvent is a BondManager event; for a slash, Amount is the challenger's reward.
type BondEvent struct {
	Tx         Hash
	LogIndex   int32
	Block      uint64
	BlockTime  time.Time
	Relayer    []byte
	Kind       string
	Amount     *big.Int
	Challenger []byte   // slashed only
	Burned     *big.Int // slashed only
}

func (w Writer) RecordBondEvent(ctx context.Context, b BondEvent) (bool, error) {
	block, err := height("block", b.Block)
	if err != nil {
		return false, err
	}
	if b.Amount == nil {
		return false, fmt.Errorf("%w: bond amount is required", ErrInvalidArgument)
	}
	var burned pgtype.Numeric
	if b.Burned != nil {
		burned = numeric(b.Burned)
	}
	var inserted bool
	err = w.q.QueryRow(ctx, "select tessera_api.record_bond_event($1, $2, $3, $4, $5, $6, $7, $8, $9)",
		b.Tx[:], b.LogIndex, block, b.BlockTime, b.Relayer, b.Kind, numeric(b.Amount),
		b.Challenger, burned).Scan(&inserted)
	return inserted, mapErr("record bond event", err)
}

// Heartbeat describes a running relayer process.
type Heartbeat struct {
	Operator       string
	EVMAddress     []byte
	NeutronAddress []byte
	Roles          []string
	Version        string
	StartedAt      time.Time
}

// Heartbeat upserts the process's row; the database stamps last_seen_at.
func (w Writer) Heartbeat(ctx context.Context, h Heartbeat) error {
	_, err := w.q.Exec(ctx, "select tessera_api.heartbeat($1, $2, $3, $4, $5, $6)",
		h.Operator, h.EVMAddress, h.NeutronAddress, h.Roles, h.Version, h.StartedAt)
	return mapErr("heartbeat", err)
}

// Cursor returns the last fully processed block of a stream, and false if it has none.
func (w Writer) Cursor(ctx context.Context, chain Chain, stream string) (uint64, bool, error) {
	var block *int64
	if err := w.q.QueryRow(ctx, "select tessera_api.get_cursor($1, $2)", string(chain), stream).Scan(&block); err != nil {
		return 0, false, mapErr("read cursor", err)
	}
	if block == nil {
		return 0, false, nil
	}
	return uint64(*block), true, nil // the column's domain is >= 0
}

// AdvanceCursor records that every block up to and including block is processed.
// Moving it backwards returns ErrCursorRegression.
func (w Writer) AdvanceCursor(ctx context.Context, chain Chain, stream string, block uint64) error {
	b, err := height("block", block)
	if err != nil {
		return err
	}
	_, err = w.q.Exec(ctx, "select tessera_api.advance_cursor($1, $2, $3)", string(chain), stream, b)
	return mapErr("advance cursor", err)
}

// PendingMessage is a sent message with no recorded execution.
type PendingMessage struct {
	ID            Hash
	DstChain      Chain
	SrcApp        Hash
	DstApp        Hash
	Nonce         uint64
	Payload       []byte
	Fee           *big.Int // nil for non-tUSDC apps
	SentBlock     uint64
	SentBlockTime time.Time
}

// MaxPage bounds every list read (the API functions refuse more).
const MaxPage = 1000

// Position is a place in the order messages are listed in: by block, then by ID.
type Position struct {
	Block uint64
	ID    Hash
}

// PendingMessages lists the unexecuted messages from one chain after a position, oldest
// first. No message has ID 0, so Position{Block: b} starts at the first message of block b.
func (w Writer) PendingMessages(ctx context.Context, src Chain, after Position, limit int) ([]PendingMessage, error) {
	from, err := height("block", after.Block)
	if err != nil {
		return nil, err
	}
	rows, err := w.q.Query(ctx, "select * from tessera_api.pending_messages_after($1, $2, $3, $4)", string(src), from, after.ID[:], limit)
	if err != nil {
		return nil, mapErr("read pending messages", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (PendingMessage, error) {
		var p PendingMessage
		var id, srcApp, dstApp []byte
		var dst string
		var nonce, fee pgtype.Numeric
		var block int64
		if err := r.Scan(&id, &dst, &srcApp, &dstApp, &nonce, &p.Payload, &fee, &block, &p.SentBlockTime); err != nil {
			return p, err
		}
		p.DstChain, p.SentBlock = Chain(dst), uint64(block)
		if err := hashes(map[*Hash][]byte{&p.ID: id, &p.SrcApp: srcApp, &p.DstApp: dstApp}); err != nil {
			return p, err
		}
		n, err := toUint64(nonce)
		if err != nil {
			return p, err
		}
		p.Nonce = n
		if fee.Valid {
			if p.Fee, err = integer(fee); err != nil {
				return p, err
			}
		}
		return p, nil
	})
	return out, mapErr("read pending messages", err)
}

// PendingHeader is a submitted header that is not yet resolved.
type PendingHeader struct {
	PendingID      Hash
	Height         uint64
	Submitter      []byte
	Deadline       time.Time
	SubmittedTx    Hash
	SubmittedBlock uint64
}

// PendingHeaders lists unresolved headers, earliest deadline first: the watcher's queue.
func (w Writer) PendingHeaders(ctx context.Context, limit int) ([]PendingHeader, error) {
	rows, err := w.q.Query(ctx, "select * from tessera_api.pending_headers($1)", limit)
	if err != nil {
		return nil, mapErr("read pending headers", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (PendingHeader, error) {
		var p PendingHeader
		var id, tx []byte
		var h, b int64
		if err := r.Scan(&id, &h, &p.Submitter, &p.Deadline, &tx, &b); err != nil {
			return p, err
		}
		p.Height, p.SubmittedBlock = uint64(h), uint64(b)
		return p, hashes(map[*Hash][]byte{&p.PendingID: id, &p.SubmittedTx: tx})
	})
	return out, mapErr("read pending headers", err)
}

// BenchmarkRun indexes one benchmark campaign; its raw data stays in benchmarks/data.
type BenchmarkRun struct {
	Kind       string
	Network    string
	CommitSHA  string
	StartedAt  time.Time
	FinishedAt *time.Time
	Samples    *int32
	Params     map[string]any
	Results    map[string]any
	RawPath    string
}

func (w Writer) RecordBenchmarkRun(ctx context.Context, b BenchmarkRun) (string, error) {
	var raw *string
	if b.RawPath != "" {
		raw = &b.RawPath
	}
	var id string
	err := w.q.QueryRow(ctx, "select tessera_api.record_benchmark_run($1, $2, $3, $4, $5, $6, $7, $8, $9)::text",
		b.Kind, b.Network, b.CommitSHA, b.StartedAt, b.FinishedAt, b.Samples, b.Params, b.Results, raw).Scan(&id)
	return id, mapErr("record benchmark run", err)
}

func numeric(v *big.Int) pgtype.Numeric {
	return pgtype.Numeric{Int: new(big.Int).Set(v), Valid: true}
}

// integer converts a numeric from an integer column. pgx returns it as Int × 10^Exp
// (10 may arrive as 1 × 10^1), so the exponent has to be applied.
func integer(n pgtype.Numeric) (*big.Int, error) {
	if !n.Valid || n.Int == nil || n.NaN || n.InfinityModifier != pgtype.Finite {
		return nil, fmt.Errorf("not an integer: %+v", n)
	}
	v := new(big.Int).Set(n.Int)
	if n.Exp >= 0 {
		return v.Mul(v, new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n.Exp)), nil)), nil
	}
	div := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(-n.Exp)), nil)
	q, r := new(big.Int).QuoRem(v, div, new(big.Int))
	if r.Sign() != 0 {
		return nil, fmt.Errorf("not an integer: %s × 10^%d", n.Int, n.Exp)
	}
	return q, nil
}

func toUint64(n pgtype.Numeric) (uint64, error) {
	v, err := integer(n)
	if err != nil {
		return 0, err
	}
	if !v.IsUint64() {
		return 0, fmt.Errorf("%s does not fit in uint64", v)
	}
	return v.Uint64(), nil
}

// height converts a block number for a bigint column.
func height(name string, v uint64) (int64, error) {
	if v > math.MaxInt64 {
		return 0, fmt.Errorf("%w: %s %d exceeds the bigint range", ErrInvalidArgument, name, v)
	}
	return int64(v), nil
}

func heights(vs map[string]uint64) (map[string]int64, error) {
	out := make(map[string]int64, len(vs))
	for name, v := range vs {
		h, err := height(name, v)
		if err != nil {
			return nil, err
		}
		out[name] = h
	}
	return out, nil
}

func hashes(dst map[*Hash][]byte) error {
	for h, b := range dst {
		if len(b) != len(h) {
			return fmt.Errorf("expected 32 bytes, got %d", len(b))
		}
		copy(h[:], b)
	}
	return nil
}

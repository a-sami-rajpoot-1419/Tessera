package roles

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"

	"github.com/ethereum/go-ethereum/common"
	"github.com/tessera-bridge/tessera/internal/chains/cosmos"
	"github.com/tessera-bridge/tessera/internal/chains/evm"
	"github.com/tessera-bridge/tessera/internal/cosmwasm"
	"github.com/tessera-bridge/tessera/internal/deployments"
	"github.com/tessera-bridge/tessera/internal/ethereum"
	"github.com/tessera-bridge/tessera/internal/store"
)

// EthUpdater keeps the Neutron eth-light-client following Sepolia's finalized chain
// (SPEC §7) and proves the execution header that waiting Sepolia → Neutron messages need.
// Updates need no bond: the contract verifies the sync committee's BLS signature, so a
// wrong update cannot be applied, and simulation catches one before it costs gas.
type EthUpdater struct {
	contract string
	neu      *cosmos.Client
	signer   *cosmwasm.Signer
	beacon   *ethereum.Beacon
	sep      *evm.Client
	st       *store.Store
	m        *Metrics
	start    uint64 // the deployment's first Sepolia block
	genesis  uint64 // beacon genesis time (Unix seconds), from the contract's config
}

// secondsPerSlot is the beacon chain's slot time (the contract's SECONDS_PER_SLOT).
const secondsPerSlot = 12

// NewEthUpdater builds the role for the deployment's eth-light-client.
func NewEthUpdater(dep *deployments.Deployment, neu *cosmos.Client, signer *cosmwasm.Signer, beacon *ethereum.Beacon, sep *evm.Client, st *store.Store, m *Metrics) *EthUpdater {
	return &EthUpdater{contract: dep.Neutron.Contracts.EthLightClient, start: dep.Sepolia.StartBlock, neu: neu, signer: signer, beacon: beacon, sep: sep, st: st, m: m}
}

// Name implements Role.
func (*EthUpdater) Name() string { return "eth-updater" }

// Step implements Role.
func (u *EthUpdater) Step(ctx context.Context) error {
	s, err := smartQuery[lcStore](ctx, u.neu, u.contract, map[string]any{"store": struct{}{}})
	if err != nil {
		return err
	}
	finSlot, err := strconv.ParseUint(s.Finalized.Slot, 10, 64)
	if err != nil {
		return fmt.Errorf("store slot: %w", err)
	}
	latest, err := u.beacon.FinalityUpdate(ctx)
	if err != nil {
		return err
	}
	kind, period := nextUpdate(finSlot, s.NextRoot != nil, latest)
	switch kind {
	case updatePeriod:
		up, err := u.beacon.PeriodUpdate(ctx, period)
		if err == nil {
			err = u.apply(ctx, up, "period_update")
		}
		// Early in a period the best update may not be applicable yet (its finalized
		// header still in the previous period); a finality update still moves the
		// client forward within the period.
		if err != nil && s.NextRoot == nil && ethereum.Period(latest.SignatureSlot) == ethereum.Period(finSlot) && latest.FinalizedSlot > finSlot {
			slog.Warn("period update not applied; applying the finality update", "err", err)
			err = u.apply(ctx, latest, "finality_update")
		}
		if err != nil {
			return err
		}
	case updateFinality:
		if err := u.apply(ctx, latest, "finality_update"); err != nil {
			return err
		}
	}
	return u.proveForMessages(ctx)
}

type updateKind int

const (
	updateNone updateKind = iota
	updateFinality
	updatePeriod
)

// nextUpdate picks what moves the client forward (consensus-specs
// process_light_client_update, as the contract implements it):
//   - while the next sync committee is unknown, the store period's best update teaches
//     it; nothing signed in a later period can be checked without it;
//   - with it known, an update signed up to one period ahead verifies; a newer finality
//     update is applied directly, and a chain more than one period ahead is followed one
//     period update at a time.
func nextUpdate(storeSlot uint64, nextKnown bool, latest ethereum.Update) (updateKind, uint64) {
	p := ethereum.Period(storeSlot)
	sig := ethereum.Period(latest.SignatureSlot)
	switch {
	case !nextKnown:
		return updatePeriod, p
	case sig > p+1:
		return updatePeriod, p + 1
	case latest.FinalizedSlot > storeSlot:
		return updateFinality, 0
	default:
		return updateNone, 0
	}
}

// neutronSlot is the beacon slot at Neutron's latest block time: the contract refuses an
// update signed after "now" as it sees it, so a newer one waits for Neutron to catch up.
func (u *EthUpdater) neutronSlot(ctx context.Context) (uint64, error) {
	if u.genesis == 0 {
		cfg, err := smartQuery[struct {
			GenesisTime string `json:"genesis_time"`
		}](ctx, u.neu, u.contract, map[string]any{"config": struct{}{}})
		if err != nil {
			return 0, err
		}
		if u.genesis, err = strconv.ParseUint(cfg.GenesisTime, 10, 64); err != nil || u.genesis == 0 {
			return 0, fmt.Errorf("eth-light-client genesis time %q", cfg.GenesisTime)
		}
	}
	h, err := u.neu.LatestHeight(ctx)
	if err != nil {
		return 0, err
	}
	t, err := u.neu.BlockTime(ctx, int64(h)) // #nosec G115 -- heights fit
	if err != nil {
		return 0, err
	}
	now := uint64(t.Unix()) // #nosec G115 -- after 1970
	if now < u.genesis {
		return 0, nil
	}
	return (now - u.genesis) / secondsPerSlot, nil
}

func (u *EthUpdater) apply(ctx context.Context, up ethereum.Update, kind string) error {
	slot, err := u.neutronSlot(ctx)
	if err != nil {
		return err
	}
	if up.SignatureSlot > slot {
		slog.Debug("update signed after Neutron's current slot; waiting", "signature_slot", up.SignatureSlot, "neutron_slot", slot)
		return nil
	}
	raw, err := ethereum.StripHex(up.Raw)
	if err != nil {
		return err
	}
	msg, err := json.Marshal(map[string]any{"update": map[string]json.RawMessage{"update": raw}})
	if err != nil {
		return err
	}
	tx, err := u.signer.Execute(ctx, u.contract, msg)
	if err != nil {
		return fmt.Errorf("eth-light-client %s (finalized slot %d): %w", kind, up.FinalizedSlot, err)
	}
	u.m.actions.WithLabelValues(u.Name(), kind).Inc()
	slog.Info("eth light client updated", "kind", kind, "finalized_slot", up.FinalizedSlot,
		"signature_slot", up.SignatureSlot, "tx", fmt.Sprintf("%X", tx.Hash), "height", tx.Height)
	return nil
}

// proveForMessages proves the client's finalized execution header when a waiting
// Sepolia → Neutron message was sent at or before it and it is not proven yet.
func (u *EthUpdater) proveForMessages(ctx context.Context) error {
	var oldest uint64 // block of the oldest message waiting
	err := eachPending(ctx, u.st, store.Sepolia, u.start, func(page []store.PendingMessage) (bool, error) {
		oldest = page[0].SentBlock
		return false, nil
	})
	if err != nil || oldest == 0 {
		return err
	}
	s, err := smartQuery[lcStore](ctx, u.neu, u.contract, map[string]any{"store": struct{}{}})
	if err != nil {
		return err
	}
	hash := common.HexToHash(s.Finalized.ExecutionBlockHash)
	hdr, err := u.sep.HeaderByHash(ctx, hash)
	if err != nil {
		return fmt.Errorf("finalized execution block %s: %w", hash, err)
	}
	n := hdr.Number.Uint64()
	if oldest > n {
		return nil // messages are newer than the finalized block: wait for finality
	}
	_, err = smartQuery[executionBlock](ctx, u.neu, u.contract, map[string]any{"execution_block": map[string]any{"block_number": n}})
	if err == nil {
		return nil // proven
	}
	if !notProven(err, n) {
		return err
	}
	rlpHeader, err := ethereum.HeaderRLP(hdr, hash)
	if err != nil {
		return err
	}
	msg, err := json.Marshal(map[string]any{"prove_execution_header": map[string]string{
		"slot": s.Finalized.Slot, "rlp_header": hex.EncodeToString(rlpHeader),
	}})
	if err != nil {
		return err
	}
	tx, err := u.signer.Execute(ctx, u.contract, msg)
	if err != nil {
		return fmt.Errorf("prove execution header %d: %w", n, err)
	}
	u.m.actions.WithLabelValues(u.Name(), "prove_execution_header").Inc()
	slog.Info("execution header proven", "block", n, "slot", s.Finalized.Slot, "tx", fmt.Sprintf("%X", tx.Hash))
	return nil
}

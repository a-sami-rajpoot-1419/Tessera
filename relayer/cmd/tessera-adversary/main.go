// Command tessera-adversary attacks a Tessera deployment the one way an optimistic light
// client invites: it submits a real Neutron header with one corrupted validator signature,
// bonded with its own key, so the deployment's watchers can be seen catching it (SPEC §6.4,
// E3). With -app-hash the header also claims that state root, which is what a watcher
// compares once such a header is finalized (E12). It is a separate binary so the relayer
// never carries attack code.
//
// Configuration comes from the environment, like the relayer's: TESSERA_DEPLOYMENTS_DIR,
// TESSERA_NETWORK, SEPOLIA_RPC_URL, NEUTRON_RPC_URL and ADVERSARY_EVM_PRIVATE_KEY.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cometbft/cometbft/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/tessera-bridge/tessera/internal/chains/cosmos"
	"github.com/tessera-bridge/tessera/internal/chains/evm"
	"github.com/tessera-bridge/tessera/internal/contracts"
	"github.com/tessera-bridge/tessera/internal/deployments"
	"github.com/tessera-bridge/tessera/internal/tendermint"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	wait := flag.Duration("wait", 0, "after submitting, wait up to this long for the header to be resolved and report how")
	appHash := flag.String("app-hash", "", "claim this app hash (32 bytes of hex) instead of the block's own")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *wait, *appHash); err != nil {
		slog.Error("adversary failed", "err", err)
		os.Exit(1)
	}
}

func env(key string) (string, error) {
	v := os.Getenv(key)
	if v == "" {
		return "", fmt.Errorf("%s is not set", key)
	}
	return v, nil
}

func run(ctx context.Context, wait time.Duration, appHash string) error {
	var vals [5]string
	for i, k := range []string{"TESSERA_DEPLOYMENTS_DIR", "TESSERA_NETWORK", "SEPOLIA_RPC_URL", "NEUTRON_RPC_URL", "ADVERSARY_EVM_PRIVATE_KEY"} {
		v, err := env(k)
		if err != nil {
			return err
		}
		vals[i] = v
	}
	dep, err := deployments.Load(vals[0], vals[1])
	if err != nil {
		return err
	}
	sep, err := evm.Dial(ctx, vals[2], dep.Sepolia.ChainID)
	if err != nil {
		return err
	}
	defer sep.Close()
	neu, err := cosmos.Dial(ctx, vals[3], dep.Neutron.ChainID)
	if err != nil {
		return err
	}
	sender, err := sep.NewSender(vals[4])
	if err != nil {
		return err
	}
	lcABI := contracts.MustABI(contracts.TendermintLightClient)
	lc := dep.Sepolia.Contracts.TendermintLightClient

	out, err := sep.Call(ctx, lc, lcABI, "latestHeight")
	if err != nil {
		return err
	}
	trusted := out[0].(uint64) //nolint:forcetypeassert // the ABI fixes the type
	head, err := neu.LatestHeight(ctx)
	if err != nil {
		return err
	}
	sh, err := neu.SignedHeader(ctx, int64(head)) // #nosec G115 -- heights fit
	if err != nil {
		return err
	}
	if appHash != "" {
		b, err := hexutil.Decode(appHash)
		if err != nil || len(b) != common.HashLength {
			return errors.New("-app-hash must be 0x and 32 bytes of hex")
		}
		sh.AppHash = b
		sh.Commit.BlockID.Hash = sh.Header.Hash()
	}
	set, err := neu.ValidatorSet(ctx, int64(head)) // #nosec G115
	if err != nil {
		return err
	}
	next, err := neu.ValidatorSet(ctx, int64(trusted)+1) // #nosec G115
	if err != nil {
		return err
	}
	sub, err := tendermint.Build(int64(trusted), sh, set, next) // #nosec G115
	if err != nil {
		return err
	}
	forged := -1
	for i, cs := range sub.Commit.Signatures {
		if cs.Flag == uint8(types.BlockIDFlagCommit) {
			cs.Signature[10] ^= 0xff // still 64 bytes; no longer the validator's signature
			forged = i
			break
		}
	}
	if forged < 0 {
		return errors.New("the commit has no signature to forge")
	}
	rcpt, err := sender.Send(ctx, lc, lcABI, nil, "submitHeader", trusted, sub)
	if err != nil {
		return fmt.Errorf("submit forged header: %w", err)
	}
	submitted := lcABI.Events["HeaderSubmitted"].ID
	var pendingID common.Hash
	for _, l := range rcpt.Logs {
		if l.Address == lc && len(l.Topics) > 1 && l.Topics[0] == submitted {
			pendingID = l.Topics[1]
		}
	}
	slog.Info("forged header submitted", "pending_id", pendingID, "height", head, "forged_index", forged,
		"adversary", sender.Address(), "tx", rcpt.TxHash)
	if wait == 0 {
		return nil
	}
	return awaitOutcome(ctx, sep, lc, pendingID, head, wait)
}

// awaitOutcome reports whether the forged header was rejected (a watcher challenged it)
// or finalized (no watcher did: the deployment is unsafe).
func awaitOutcome(ctx context.Context, sep *evm.Client, lc common.Address, id common.Hash, height uint64, wait time.Duration) error {
	lcABI := contracts.MustABI(contracts.TendermintLightClient)
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		out, err := sep.Call(ctx, lc, lcABI, "pendingHeader", id)
		if err != nil {
			return err
		}
		p, err := contracts.Convert[contracts.PendingHeader](out[0])
		if err != nil {
			return err
		}
		if p.Submitter == (common.Address{}) {
			_, err := sep.Call(ctx, lc, lcABI, "finalizedAppHash", height)
			if contracts.IsRevert(err, "NotFinalized") {
				slog.Info("forged header rejected: a watcher challenged it", "pending_id", id)
				return nil
			}
			return fmt.Errorf("forged header at height %d was finalized: no watcher challenged it", height)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("forged header still pending after %s", wait)
		case <-time.After(2 * time.Second):
		}
	}
}

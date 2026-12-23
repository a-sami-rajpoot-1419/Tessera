// Command tessera-adversary attacks a Tessera deployment the one way an optimistic light
// client invites: it submits a real Neutron header with one corrupted validator signature,
// bonded with its own key, so the deployment's watchers can be seen catching it (SPEC §6.4,
// E3). With -app-hash the header also claims that state root, which is what a watcher
// compares once such a header is finalized (E12). It is a separate binary so the relayer
// never carries attack code.
//
// With -serve it keeps running and forges a header each time a visitor of the website asks
// for one, within the limits the database sets (serve.go).
//
// Configuration comes from the environment, like the relayer's: TESSERA_DEPLOYMENTS_DIR,
// TESSERA_NETWORK, SEPOLIA_RPC_URL, NEUTRON_RPC_URL and ADVERSARY_EVM_PRIVATE_KEY; -serve also
// needs TESSERA_DATABASE_URL.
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
	"github.com/tessera-bridge/tessera/internal/store"
	"github.com/tessera-bridge/tessera/internal/tendermint"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	wait := flag.Duration("wait", 0, "after submitting, wait up to this long for the header to be resolved and report how")
	appHash := flag.String("app-hash", "", "claim this app hash (32 bytes of hex) instead of the block's own")
	serve := flag.Bool("serve", false, "keep running and forge a header for each request the website queues")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *serve, *wait, *appHash); err != nil {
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

func run(ctx context.Context, serve bool, wait time.Duration, appHash string) error {
	if serve && (wait != 0 || appHash != "") {
		return errors.New("-serve takes neither -wait nor -app-hash")
	}
	a, err := dial(ctx)
	if err != nil {
		return err
	}
	defer a.sep.Close()
	if serve {
		return a.serveRequests(ctx)
	}
	h, err := a.forge(ctx, appHash)
	if err != nil || wait == 0 {
		return err
	}
	return awaitOutcome(ctx, a.sep, a.lc, common.Hash(h.PendingID), h.Height, wait)
}

// attacker holds the connections and the key the attack is made with.
type attacker struct {
	sep    *evm.Client
	neu    *cosmos.Client
	sender *evm.Sender
	lc     common.Address
	bonds  common.Address
}

func dial(ctx context.Context) (*attacker, error) {
	var vals [5]string
	for i, k := range []string{"TESSERA_DEPLOYMENTS_DIR", "TESSERA_NETWORK", "SEPOLIA_RPC_URL", "NEUTRON_RPC_URL", "ADVERSARY_EVM_PRIVATE_KEY"} {
		v, err := env(k)
		if err != nil {
			return nil, err
		}
		vals[i] = v
	}
	dep, err := deployments.Load(vals[0], vals[1])
	if err != nil {
		return nil, err
	}
	neu, err := cosmos.Dial(ctx, vals[3], dep.Neutron.ChainID)
	if err != nil {
		return nil, err
	}
	sep, err := evm.Dial(ctx, vals[2], dep.Sepolia.ChainID)
	if err != nil {
		return nil, err
	}
	sender, err := sep.NewSender(vals[4])
	if err != nil {
		sep.Close()
		return nil, err
	}
	return &attacker{sep: sep, neu: neu, sender: sender,
		lc: dep.Sepolia.Contracts.TendermintLightClient, bonds: dep.Sepolia.Contracts.BondManager}, nil
}

// forge submits the newest Neutron header with one validator signature corrupted. An empty
// appHash keeps the block's own state root.
func (a *attacker) forge(ctx context.Context, appHash string) (*store.ForgedHeader, error) {
	lcABI := contracts.MustABI(contracts.TendermintLightClient)
	out, err := a.sep.Call(ctx, a.lc, lcABI, "latestHeight")
	if err != nil {
		return nil, err
	}
	trusted := out[0].(uint64) //nolint:forcetypeassert // the ABI fixes the type
	head, err := a.neu.LatestHeight(ctx)
	if err != nil {
		return nil, err
	}
	sh, err := a.neu.SignedHeader(ctx, int64(head)) // #nosec G115 -- heights fit
	if err != nil {
		return nil, err
	}
	if appHash != "" {
		b, err := hexutil.Decode(appHash)
		if err != nil || len(b) != common.HashLength {
			return nil, errors.New("-app-hash must be 0x and 32 bytes of hex")
		}
		sh.AppHash = b
		sh.Commit.BlockID.Hash = sh.Header.Hash()
	}
	set, err := a.neu.ValidatorSet(ctx, int64(head)) // #nosec G115
	if err != nil {
		return nil, err
	}
	next, err := a.neu.ValidatorSet(ctx, int64(trusted)+1) // #nosec G115
	if err != nil {
		return nil, err
	}
	sub, err := tendermint.Build(int64(trusted), sh, set, next) // #nosec G115
	if err != nil {
		return nil, err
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
		return nil, errors.New("the commit has no signature to forge")
	}
	rcpt, err := a.sender.Send(ctx, a.lc, lcABI, nil, "submitHeader", trusted, sub)
	if err != nil {
		return nil, fmt.Errorf("submit forged header: %w", err)
	}
	h := &store.ForgedHeader{Height: head, Tx: store.Hash(rcpt.TxHash)}
	submitted := lcABI.Events["HeaderSubmitted"].ID
	for _, l := range rcpt.Logs {
		if l.Address == a.lc && len(l.Topics) > 1 && l.Topics[0] == submitted {
			h.PendingID = store.Hash(l.Topics[1])
		}
	}
	slog.Info("forged header submitted", "pending_id", common.Hash(h.PendingID), "height", head, "forged_index", forged,
		"adversary", a.sender.Address(), "tx", rcpt.TxHash)
	return h, nil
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

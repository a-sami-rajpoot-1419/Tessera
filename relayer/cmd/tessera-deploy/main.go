// Command tessera-deploy creates a complete Tessera deployment on public testnets: the
// Sepolia contracts (contracts-evm/script/Deploy.s.sol, run with forge) and the CosmWasm
// contracts, each light client starting from a checkpoint read from the other chain.
//
//	tessera-deploy [-root ..] [-check] <network>
//
// Parameters come from deployments/config/<network>.json. Every step is written to
// deployments/records/<network>.json as it completes, and a later run continues from there.
// At the end it reads the contracts back, checks how they are wired, and only then writes
// the manifest deployments/<network>.json. With -check it only does that last part's checks
// on the chains: endpoints, balances and, when deployed, the wiring.
//
// Environment: SEPOLIA_RPC_URL, SEPOLIA_BEACON_URL, NEUTRON_RPC_URL,
// SEPOLIA_DEPLOYER_PRIVATE_KEY and NEUTRON_DEPLOYER_MNEMONIC. Keys are never written,
// logged or passed as arguments. The deployer owns both sides and is their guardian.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"math/big"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/tessera-bridge/tessera/internal/chains/cosmos"
	"github.com/tessera-bridge/tessera/internal/chains/evm"
	"github.com/tessera-bridge/tessera/internal/contracts"
	"github.com/tessera-bridge/tessera/internal/cosmwasm"
	"github.com/tessera-bridge/tessera/internal/deployments"
	"github.com/tessera-bridge/tessera/internal/ethereum"
	"google.golang.org/protobuf/encoding/protowire"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	root := flag.String("root", "..", "repository root")
	check := flag.Bool("check", false, "send nothing: check endpoints, balances and an existing deployment")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: tessera-deploy [-root DIR] [-check] <network>")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *root, flag.Arg(0), *check); err != nil {
		slog.Error("deployment stopped", "err", err)
		os.Exit(1)
	}
}

type deployer struct {
	root   string
	cfg    config
	rec    *record
	sep    *evm.Client
	neu    *cosmos.Client
	beacon *ethereum.Beacon
	sender *evm.Sender
	signer *cosmwasm.Signer
	evmKey string // 0x-prefixed, for forge's environment
}

func run(ctx context.Context, root, network string, check bool) error {
	d, err := newDeployer(ctx, root, network)
	if err != nil {
		return err
	}
	defer d.sep.Close()
	if err := d.preflight(ctx); err != nil {
		return err
	}
	if !check {
		for _, s := range []func(context.Context) error{
			d.cosmosOutbox, d.sepolia, d.ethLightClient, d.cosmosInbox, d.bridgeMint, d.connect,
		} {
			if err := s(ctx); err != nil {
				return err
			}
		}
	}
	if len(d.rec.Contracts) == 0 {
		slog.Info("nothing is deployed yet")
		return nil
	}
	dep, err := d.manifest()
	if err != nil {
		return err
	}
	if err := d.verify(ctx, dep); err != nil {
		return err
	}
	if check {
		slog.Info("the deployment is wired as recorded")
		return nil
	}
	path := filepath.Join(d.root, "deployments", network+".json")
	if err := writeJSON(path, dep); err != nil {
		return err
	}
	slog.Info("deployment complete", "manifest", path, "record", d.rec.path)
	return nil
}

func newDeployer(ctx context.Context, root, network string) (*deployer, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	var env [5]string
	for i, k := range []string{
		"SEPOLIA_RPC_URL", "SEPOLIA_BEACON_URL", "NEUTRON_RPC_URL", "SEPOLIA_DEPLOYER_PRIVATE_KEY", "NEUTRON_DEPLOYER_MNEMONIC",
	} {
		if env[i] = os.Getenv(k); env[i] == "" {
			return nil, fmt.Errorf("%s is not set", k)
		}
	}
	d := &deployer{root: root, evmKey: "0x" + strings.TrimPrefix(env[3], "0x")}
	if d.cfg, err = loadConfig(filepath.Join(root, "deployments"), network); err != nil {
		return nil, err
	}
	if d.rec, err = openRecord(filepath.Join(root, "deployments"), d.cfg); err != nil {
		return nil, err
	}
	if d.sep, err = evm.Dial(ctx, env[0], d.cfg.SepoliaChainID); err != nil {
		return nil, err
	}
	if d.beacon, err = ethereum.NewBeacon(env[1]); err != nil {
		return nil, err
	}
	if d.neu, err = cosmos.Dial(ctx, env[2], d.cfg.CosmosChainID); err != nil {
		return nil, err
	}
	if d.sender, err = d.sep.NewSender(env[3]); err != nil {
		return nil, err
	}
	key, err := cosmwasm.KeyFromMnemonic(env[4])
	if err != nil {
		return nil, err
	}
	d.signer, err = cosmwasm.NewSigner(d.neu, d.cfg.Chain, key)
	return d, err
}

// preflight prints both balances and, before a new deployment, requires the configured
// minimums. A continued run has already spent part of them, so it only prints.
func (d *deployer) preflight(ctx context.Context) error {
	var hexWei hexutil.Big
	if err := d.sep.RPC().CallContext(ctx, &hexWei, "eth_getBalance", d.sender.Address(), "latest"); err != nil {
		return errors.New("sepolia balance could not be read") // the error may hold the URL
	}
	fees, err := d.signer.Balance(ctx, d.cfg.Chain.FeeDenom)
	if err != nil {
		return err
	}
	slog.Info("deployer", "chain", "sepolia", "address", d.sender.Address(), "wei", (*big.Int)(&hexWei))
	slog.Info("deployer", "chain", d.cfg.CosmosChainID, "address", d.signer.Address(), d.cfg.Chain.FeeDenom, fees)
	unbonding, err := d.unbondingSeconds(ctx)
	if err != nil {
		return err
	}
	// CometBFT light clients are safe only while misbehaving validators can still lose their
	// stake, so the trusting period stays within 2/3 of the unbonding period (SPEC §6.1).
	if d.cfg.LightClient.TrustingPeriod > unbonding/3*2 {
		return fmt.Errorf("the trusting period is %d s, above 2/3 of the chain's %d s unbonding period", d.cfg.LightClient.TrustingPeriod, unbonding)
	}
	if len(d.rec.Txs) > 0 {
		if d.rec.SepoliaOwner != d.sender.Address().Hex() || d.rec.CosmosOwner != d.signer.Address() {
			return errors.New("the recorded deployment was made with other keys")
		}
		return nil
	}
	if (*big.Int)(&hexWei).Cmp(&d.cfg.MinDeployerWei.Int) < 0 {
		return fmt.Errorf("fund %s on sepolia with at least %s wei", d.sender.Address(), &d.cfg.MinDeployerWei.Int)
	}
	if fees.Cmp(&d.cfg.MinDeployerFees.Int) < 0 {
		return fmt.Errorf("fund %s with at least %s%s", d.signer.Address(), &d.cfg.MinDeployerFees.Int, d.cfg.Chain.FeeDenom)
	}
	return nil
}

// unbondingSeconds reads the chain's unbonding period (cosmos.staking.v1beta1.Query/Params:
// params is field 1, its unbonding_time field 1, whose seconds are varint field 1).
func (d *deployer) unbondingSeconds(ctx context.Context) (uint64, error) {
	res, err := d.neu.ABCIQuery(ctx, "/cosmos.staking.v1beta1.Query/Params", nil, 0, false)
	if err != nil {
		return 0, err
	}
	b := res.Value
	for range 2 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 || num != 1 || typ != protowire.BytesType {
			return 0, errors.New("staking params: unexpected encoding")
		}
		v, m := protowire.ConsumeBytes(b[n:])
		if m < 0 {
			return 0, protowire.ParseError(m)
		}
		b = v
	}
	num, typ, n := protowire.ConsumeTag(b)
	if n < 0 || num != 1 || typ != protowire.VarintType {
		return 0, errors.New("staking params: no unbonding period")
	}
	s, m := protowire.ConsumeVarint(b[n:])
	if m < 0 {
		return 0, protowire.ParseError(m)
	}
	return s, nil
}

func (d *deployer) done(name string) bool { return d.rec.Contracts[name] != "" }

func (d *deployer) log(name string, tx cosmos.Tx) {
	d.rec.Txs = append(d.rec.Txs, step{Name: name, Chain: d.cfg.CosmosChainID, Tx: fmt.Sprintf("%X", tx.Hash), Gas: uint64(max(tx.Gas, 0))}) // #nosec G115
	slog.Info("done", "step", name, "gas", tx.Gas)
}

// create uploads a contract (once) and instantiates it (once).
func (d *deployer) create(ctx context.Context, wasm, name string, msg []byte, funds *big.Int) error {
	c, ok := d.rec.Code[wasm]
	if !ok {
		b, err := os.ReadFile(filepath.Join(d.root, "contracts-cosmwasm", "artifacts", wasm+".wasm")) // #nosec G304 -- fixed names
		if err != nil {
			return fmt.Errorf("%w (run `make wasm` first)", err)
		}
		id, tx, err := d.signer.Store(ctx, b)
		if err != nil {
			return fmt.Errorf("store %s: %w", wasm, err)
		}
		c = code{ID: id, Checksum: fmt.Sprintf("%x", sha256.Sum256(b))}
		d.rec.Code[wasm] = c
		d.log("store "+wasm, tx)
		if err := d.rec.save(); err != nil {
			return err
		}
	}
	addr, tx, err := d.signer.Instantiate(ctx, c.ID, "tessera-"+strings.ReplaceAll(wasm, "_", "-"), msg, funds)
	if err != nil {
		return fmt.Errorf("instantiate %s: %w", wasm, err)
	}
	d.rec.Contracts[name] = addr
	d.log("instantiate "+wasm, tx)
	return d.rec.save()
}

func plainHex(h common.Hash) string { return strings.TrimPrefix(h.Hex(), "0x") }

func (d *deployer) domains() (sepolia, cosmos common.Hash) {
	return deployments.Domain("eip155:" + strconv.FormatUint(d.cfg.SepoliaChainID, 10)), deployments.Domain("cosmos:" + d.cfg.CosmosChainID)
}

func (d *deployer) cosmosOutbox(ctx context.Context) error {
	if d.done("cosmos_outbox") {
		return nil
	}
	commit, err := d.cleanCommit(ctx)
	if err != nil {
		return err
	}
	d.rec.Commit, d.rec.SepoliaOwner, d.rec.CosmosOwner = commit, d.sender.Address().Hex(), d.signer.Address()
	if d.rec.StartHeight, err = d.neu.LatestHeight(ctx); err != nil {
		return err
	}
	_, local := d.domains()
	msg, err := json.Marshal(map[string]string{"local_domain": plainHex(local), "owner": d.signer.Address()})
	if err != nil {
		return err
	}
	return d.create(ctx, "outbox", "cosmos_outbox", msg, nil)
}

// cleanCommit is the commit being deployed. Contract sources must match it, or the record
// would name code nobody can rebuild.
func (d *deployer) cleanCommit(ctx context.Context) (string, error) {
	git := func(args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, "git", append([]string{"-C", d.root}, args...)...).Output() // #nosec G204 -- fixed arguments
		return strings.TrimSpace(string(out)), err
	}
	dirty, err := git("status", "--porcelain", "--", "contracts-evm/src", "contracts-evm/script", "contracts-cosmwasm")
	if err != nil {
		return "", fmt.Errorf("git status: %w", err)
	}
	if dirty != "" {
		return "", errors.New("the contract sources have uncommitted changes; commit them first")
	}
	return git("rev-parse", "HEAD")
}

// sepolia runs Deploy.s.sol with a fresh, verified Tendermint checkpoint. Forge sends its
// transactions as one step: when it fails half way, the next run deploys that side afresh.
func (d *deployer) sepolia(ctx context.Context) error {
	if d.done("sepolia_outbox") {
		return nil
	}
	head, err := d.neu.LatestHeight(ctx)
	if err != nil {
		return err
	}
	h := int64(head) - 2 // #nosec G115 -- heights fit; behind the head, so every node has the commit
	sh, err := d.neu.SignedHeader(ctx, h)
	if err != nil {
		return err
	}
	vals, err := d.neu.ValidatorSet(ctx, h)
	if err != nil {
		return err
	}
	if err := vals.VerifyCommitLight(d.cfg.CosmosChainID, sh.Commit.BlockID, h, sh.Commit); err != nil {
		return fmt.Errorf("checkpoint header %d is not signed by its validators: %w", h, err)
	}
	if string(vals.Hash()) != string(sh.ValidatorsHash) || string(sh.Hash()) != string(sh.Commit.BlockID.Hash) {
		return fmt.Errorf("checkpoint header %d does not match its commit", h)
	}
	dep := &deployments.Neutron{Chain: d.cfg.Chain}
	outbox, err := dep.Contract(d.rec.Contracts["cosmos_outbox"])
	if err != nil {
		return err
	}
	lc := d.cfg.LightClient
	cmd := exec.CommandContext(ctx, "forge", "script", "script/Deploy.s.sol", "--rpc-url", "sepolia", "--broadcast", "--slow", "--non-interactive")
	cmd.Dir = filepath.Join(d.root, "contracts-evm")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "NEUTRON_DEPLOYER_MNEMONIC=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	for k, v := range map[string]string{
		"SEPOLIA_DEPLOYER_PRIVATE_KEY":    d.evmKey,
		"NEUTRON_CHAIN_ID":                d.cfg.CosmosChainID,
		"NEUTRON_OUTBOX":                  hexutil.Encode(outbox),
		"TM_TRUSTING_PERIOD":              strconv.FormatUint(lc.TrustingPeriod, 10),
		"TM_MAX_CLOCK_DRIFT":              strconv.FormatUint(lc.MaxClockDrift, 10),
		"TM_CHALLENGE_WINDOW":             strconv.FormatUint(lc.ChallengeWindow, 10),
		"TM_MIN_BOND":                     lc.MinBond.String(),
		"VAULT_RATE_LIMIT":                d.cfg.RateLimit.String(),
		"TM_TRUSTED_HEIGHT":               strconv.FormatInt(h, 10),
		"TM_TRUSTED_APP_HASH":             hexutil.Encode(sh.AppHash),
		"TM_TRUSTED_VALIDATORS_HASH":      hexutil.Encode(sh.ValidatorsHash),
		"TM_TRUSTED_NEXT_VALIDATORS_HASH": hexutil.Encode(sh.NextValidatorsHash),
		"TM_TRUSTED_TIMESTAMP_NS":         strconv.FormatInt(sh.Time.UnixNano(), 10),
	} {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	started := time.Now()
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("forge script: %w", err)
	}
	t := &d.rec.Checkpoints.Tendermint
	t.Height, t.Hash, t.Time = uint64(h), hexutil.Encode(sh.Hash()), sh.Time.UTC().Format(time.RFC3339Nano) // #nosec G115
	if err := d.readBroadcast(started); err != nil {
		return err
	}
	out, err := d.sep.Call(ctx, common.HexToAddress(d.rec.Contracts["tendermint_light_client"]),
		contracts.MustABI(contracts.TendermintLightClient), "bonds")
	if err != nil {
		return err
	}
	bonds, err := contracts.Convert[common.Address](out[0])
	if err != nil {
		return err
	}
	d.rec.Contracts["bond_manager"] = bonds.Hex()
	return d.rec.save()
}

// readBroadcast takes the addresses, blocks and gas from the file forge wrote for this run.
func (d *deployer) readBroadcast(since time.Time) error {
	path := filepath.Join(d.root, "contracts-evm", "broadcast", "Deploy.s.sol", strconv.FormatUint(d.cfg.SepoliaChainID, 10), "run-latest.json")
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.ModTime().Before(since) {
		return errors.New("forge wrote no broadcast file for this run")
	}
	raw, err := os.ReadFile(path) // #nosec G304 -- fixed path under the repository
	if err != nil {
		return err
	}
	b, err := parseBroadcast(raw)
	if err != nil {
		return err
	}
	for name, key := range map[string]string{
		contracts.TUSDC: "tusdc", contracts.TendermintLightClient: "tendermint_light_client", contracts.Outbox: "sepolia_outbox",
		contracts.Inbox: "sepolia_inbox", contracts.BridgeVault: "bridge_vault",
	} {
		a, ok := b.created[name]
		if !ok {
			return fmt.Errorf("forge created no %s", name)
		}
		d.rec.Contracts[key] = a.Hex()
	}
	d.rec.StartBlock = b.firstBlock
	d.rec.Txs = append(d.rec.Txs, b.steps...)
	return nil
}

type broadcast struct {
	created    map[string]common.Address
	firstBlock uint64
	steps      []step
}

func parseBroadcast(raw []byte) (broadcast, error) {
	var f struct {
		Transactions []struct {
			Hash     common.Hash     `json:"hash"`
			Type     string          `json:"transactionType"`
			Name     string          `json:"contractName"`
			Address  *common.Address `json:"contractAddress"`
			Function string          `json:"function"`
		} `json:"transactions"`
		Receipts []struct {
			Hash   common.Hash    `json:"transactionHash"`
			Status hexutil.Uint64 `json:"status"`
			Gas    hexutil.Uint64 `json:"gasUsed"`
			Block  hexutil.Uint64 `json:"blockNumber"`
		} `json:"receipts"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return broadcast{}, fmt.Errorf("forge broadcast file: %w", err)
	}
	b := broadcast{created: map[string]common.Address{}}
	gas := map[common.Hash]uint64{}
	for _, r := range f.Receipts {
		if r.Status != 1 {
			return broadcast{}, fmt.Errorf("sepolia tx %s failed", r.Hash)
		}
		gas[r.Hash] = uint64(r.Gas)
		if b.firstBlock == 0 || uint64(r.Block) < b.firstBlock {
			b.firstBlock = uint64(r.Block)
		}
	}
	for _, t := range f.Transactions {
		used, ok := gas[t.Hash]
		if !ok {
			return broadcast{}, fmt.Errorf("sepolia tx %s has no receipt", t.Hash)
		}
		name := "create " + t.Name
		if t.Type == "CREATE" && t.Address != nil {
			b.created[t.Name] = *t.Address
		} else {
			name = t.Name + "." + strings.SplitN(t.Function, "(", 2)[0]
		}
		b.steps = append(b.steps, step{Name: name, Chain: "sepolia", Tx: t.Hash.Hex(), Gas: used})
	}
	return b, nil
}

func (d *deployer) ethLightClient(ctx context.Context) error {
	if d.done("eth_light_client") {
		return nil
	}
	cp, err := d.beacon.FinalizedCheckpoint(ctx)
	if err != nil {
		return err
	}
	msg, err := cp.InstantiateMsg(d.signer.Address())
	if err != nil {
		return err
	}
	e := &d.rec.Checkpoints.Ethereum
	e.Slot, e.BlockRoot = cp.Slot, cp.BlockRoot
	return d.create(ctx, "eth_light_client", "eth_light_client", msg, nil)
}

func (d *deployer) cosmosInbox(ctx context.Context) error {
	if d.done("cosmos_inbox") {
		return nil
	}
	remote, local := d.domains()
	msg, err := json.Marshal(map[string]string{
		"local_domain": plainHex(local), "remote_domain": plainHex(remote),
		"remote_outbox": strings.ToLower(strings.TrimPrefix(d.rec.Contracts["sepolia_outbox"], "0x")),
		"light_client":  d.rec.Contracts["eth_light_client"],
	})
	if err != nil {
		return err
	}
	return d.create(ctx, "inbox", "cosmos_inbox", msg, nil)
}

// app32 is an EVM address as the 32-byte app address messages use (SPEC §4.2).
func app32(addr string) common.Hash {
	return common.BytesToHash(common.HexToAddress(addr).Bytes())
}

func (d *deployer) bridgeMint(ctx context.Context) error {
	if d.done("bridge_mint") {
		return nil
	}
	remote, _ := d.domains()
	msg, err := json.Marshal(map[string]string{
		"outbox": d.rec.Contracts["cosmos_outbox"], "inbox": d.rec.Contracts["cosmos_inbox"],
		"remote_domain": plainHex(remote), "remote_app": plainHex(app32(d.rec.Contracts["bridge_vault"])),
		"subdenom": "tusdc", "owner": d.signer.Address(), "guardian": d.signer.Address(), "rate_limit": d.cfg.RateLimit.String(),
	})
	if err != nil {
		return err
	}
	return d.create(ctx, "bridge_mint", "bridge_mint", msg, &d.cfg.DenomCreationFee.Int)
}

// connect registers the bridge-mint with its outbox and with the Sepolia vault. Each part
// is skipped when the chain already shows it done.
func (d *deployer) connect(ctx context.Context) error {
	mint := d.rec.Contracts["bridge_mint"]
	registered, err := d.appRegistered(ctx, mint)
	if err != nil {
		return err
	}
	if !registered {
		msg, err := json.Marshal(map[string]any{"set_app": map[string]any{"app": mint, "enabled": true}})
		if err != nil {
			return err
		}
		tx, err := d.signer.Execute(ctx, d.rec.Contracts["cosmos_outbox"], msg)
		if err != nil {
			return fmt.Errorf("register bridge-mint: %w", err)
		}
		d.log("outbox.set_app", tx)
		if err := d.rec.save(); err != nil {
			return err
		}
	}
	remote, err := d.remoteApp(ctx)
	if err != nil {
		return err
	}
	if remote != (common.Hash{}) {
		return nil // verify checks that it is the right one
	}
	want, err := (&deployments.Neutron{Chain: d.cfg.Chain}).Contract(mint)
	if err != nil {
		return err
	}
	rcpt, err := d.sender.Send(ctx, common.HexToAddress(d.rec.Contracts["bridge_vault"]), contracts.MustABI(contracts.BridgeVault), nil,
		"setRemoteApp", common.BytesToHash(want))
	if err != nil {
		return fmt.Errorf("set the vault's remote app: %w", err)
	}
	d.rec.Txs = append(d.rec.Txs, step{Name: "BridgeVault.setRemoteApp", Chain: "sepolia", Tx: rcpt.TxHash.Hex(), Gas: rcpt.GasUsed})
	slog.Info("done", "step", "BridgeVault.setRemoteApp", "gas", rcpt.GasUsed)
	return d.rec.save()
}

func (d *deployer) appRegistered(ctx context.Context, app string) (bool, error) {
	q, err := json.Marshal(map[string]any{"is_app": map[string]string{"app": app}})
	if err != nil {
		return false, err
	}
	out, err := d.neu.SmartQuery(ctx, d.rec.Contracts["cosmos_outbox"], q)
	if err != nil {
		return false, err
	}
	var on bool
	return on, json.Unmarshal(out, &on)
}

func (d *deployer) remoteApp(ctx context.Context) (common.Hash, error) {
	out, err := d.sep.Call(ctx, common.HexToAddress(d.rec.Contracts["bridge_vault"]), contracts.MustABI(contracts.BridgeVault), "remoteApp")
	if err != nil {
		return common.Hash{}, err
	}
	h, ok := out[0].([32]byte)
	if !ok {
		return common.Hash{}, errors.New("remoteApp did not return bytes32")
	}
	return h, nil
}

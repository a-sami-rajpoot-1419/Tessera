// Command tessera-keys creates the keys of a new testnet deployment: a deployer, two
// independent operators and the attack demonstration's adversary. Each gets its own file in
// -out, readable by its owner only, in the variables tessera-deploy, tessera and
// tessera-adversary read. It prints addresses, never keys, and never replaces a file.
//
//	tessera-keys [-out ../.secrets] [-deployments ../deployments] <network>
package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/cosmos/go-bip39"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/tessera-bridge/tessera/internal/cosmwasm"
	"github.com/tessera-bridge/tessera/internal/deployments"
)

type holder struct {
	name             string
	evmVar, cosmoVar string // cosmoVar is empty for a holder that needs no Cosmos account
}

var holders = []holder{
	{"deployer", "SEPOLIA_DEPLOYER_PRIVATE_KEY", "NEUTRON_DEPLOYER_MNEMONIC"},
	{"operator-a", "RELAYER_EVM_PRIVATE_KEY", "RELAYER_NEUTRON_MNEMONIC"},
	{"operator-b", "RELAYER_EVM_PRIVATE_KEY", "RELAYER_NEUTRON_MNEMONIC"},
	{"adversary", "ADVERSARY_EVM_PRIVATE_KEY", ""},
}

func main() {
	out := flag.String("out", "../.secrets", "folder for the key files")
	deps := flag.String("deployments", "../deployments", "deployments folder")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: tessera-keys [-out DIR] [-deployments DIR] <network>")
		os.Exit(2)
	}
	if err := run(os.Stdout, *out, *deps, flag.Arg(0)); err != nil {
		fmt.Fprintln(os.Stderr, "tessera-keys:", err)
		os.Exit(1)
	}
}

func run(w io.Writer, out, deps, network string) error {
	raw, err := os.ReadFile(filepath.Join(deps, "config", network+".json")) // #nosec G304 -- operator-chosen path
	if err != nil {
		return err
	}
	var cfg struct {
		Chain deployments.CosmosChain `json:"chain"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return err
	}
	if cfg.Chain.Bech32Prefix == "" {
		return errors.New("the deployment config has no chain settings")
	}
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}
	for _, h := range holders {
		path := filepath.Join(out, network+"-"+h.name+".env")
		// O_EXCL: a key that already holds funds is never overwritten.
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- operator-chosen path
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%s exists; nothing more was created", path)
		}
		if err != nil {
			return err
		}
		body, evmAddr, cosmosAddr, err := generate(h, cfg.Chain)
		if err != nil {
			return errors.Join(err, f.Close())
		}
		_, err = f.WriteString(body)
		if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
			return err
		}
		fmt.Fprintf(w, "%-10s  sepolia  %s\n", h.name, evmAddr)
		if cosmosAddr != "" {
			fmt.Fprintf(w, "%-10s  %-7s  %s\n", "", cfg.Chain.Bech32Prefix, cosmosAddr)
		}
	}
	return nil
}

func generate(h holder, chain deployments.CosmosChain) (body, evmAddr, cosmosAddr string, err error) {
	key, err := crypto.GenerateKey()
	if err != nil {
		return "", "", "", err
	}
	evmAddr = crypto.PubkeyToAddress(key.PublicKey).Hex()
	body = fmt.Sprintf("# Tessera %s (testnet only). Keep this file private.\n# %s\n%s=0x%s\n",
		h.name, evmAddr, h.evmVar, hex.EncodeToString(crypto.FromECDSA(key)))
	if h.cosmoVar == "" {
		return body, evmAddr, "", nil
	}
	entropy, err := bip39.NewEntropy(256)
	if err != nil {
		return "", "", "", err
	}
	phrase, err := bip39.NewMnemonic(entropy)
	if err != nil {
		return "", "", "", err
	}
	priv, err := cosmwasm.KeyFromMnemonic(phrase)
	if err != nil {
		return "", "", "", err
	}
	s, err := cosmwasm.NewSigner(nil, chain, priv)
	if err != nil {
		return "", "", "", err
	}
	// Quoted, because the files are read with `. file` and the phrase has spaces.
	return body + fmt.Sprintf("# %s\n%s=\"%s\"\n", s.Address(), h.cosmoVar, phrase), evmAddr, s.Address(), nil
}

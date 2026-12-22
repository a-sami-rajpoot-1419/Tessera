package cosmwasm

import (
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/btcsuite/btcd/btcutil/hdkeychain"
	"github.com/btcsuite/btcd/chaincfg"
	"github.com/cosmos/go-bip39"
)

// cosmosCoinType is SLIP-44's coin type for Cosmos chains; Neutron uses the Cosmos path.
const cosmosCoinType = 118

// KeyFromMnemonic derives the secp256k1 key at m/44'/118'/0'/0/0 from a BIP-39 phrase
// (no passphrase), as `neutrond keys add --recover` does. It returns the key as hex. The
// phrase is checked against the BIP-39 word list and checksum; errors never echo it.
func KeyFromMnemonic(mnemonic string) (string, error) {
	if !bip39.IsMnemonicValid(mnemonic) {
		return "", errors.New("neutron mnemonic: not a valid BIP-39 phrase")
	}
	seed, err := bip39.NewSeedWithErrorChecking(mnemonic, "")
	if err != nil {
		return "", errors.New("neutron mnemonic: not a valid BIP-39 phrase")
	}
	// The master key derivation (HMAC-SHA512 with "Bitcoin seed") is the same for every
	// BIP-32 coin; the network parameters only affect serialization, which is not used.
	k, err := hdkeychain.NewMaster(seed, &chaincfg.MainNetParams)
	if err != nil {
		return "", fmt.Errorf("neutron key: %w", err)
	}
	for _, idx := range []uint32{
		hdkeychain.HardenedKeyStart + 44,
		hdkeychain.HardenedKeyStart + cosmosCoinType,
		hdkeychain.HardenedKeyStart + 0,
		0, 0,
	} {
		if k, err = k.Derive(idx); err != nil {
			return "", fmt.Errorf("neutron key: %w", err)
		}
	}
	priv, err := k.ECPrivKey()
	if err != nil {
		return "", fmt.Errorf("neutron key: %w", err)
	}
	return hex.EncodeToString(priv.Serialize()), nil
}

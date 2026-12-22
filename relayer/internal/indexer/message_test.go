package indexer

import (
	"encoding/json"
	"math/big"
	"os"
	"strconv"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/stretchr/testify/require"
)

// The cross-language vectors shared with the Solidity and Rust implementations.
const vectorsPath = "../../../test-vectors/messages.json"

type vectorFile struct {
	Messages []struct {
		Name    string `json:"name"`
		Message struct {
			Version   uint8         `json:"version"`
			SrcDomain common.Hash   `json:"src_domain"`
			SrcApp    common.Hash   `json:"src_app"`
			Nonce     string        `json:"nonce"`
			DstDomain common.Hash   `json:"dst_domain"`
			DstApp    common.Hash   `json:"dst_app"`
			Payload   hexutil.Bytes `json:"payload"`
		} `json:"message"`
		ID common.Hash `json:"id"`
	} `json:"messages"`
	Payloads []struct {
		Name            string        `json:"name"`
		RecipientLength int           `json:"recipient_length"`
		Recipient       hexutil.Bytes `json:"recipient"`
		Amount          string        `json:"amount"`
		Fee             string        `json:"fee"`
		Payload         hexutil.Bytes `json:"payload"`
	} `json:"payloads"`
}

func loadVectors(t *testing.T) vectorFile {
	t.Helper()
	raw, err := os.ReadFile(vectorsPath)
	require.NoError(t, err)
	var v vectorFile
	require.NoError(t, json.Unmarshal(raw, &v))
	require.NotEmpty(t, v.Messages)
	require.NotEmpty(t, v.Payloads)
	return v
}

func vectorMessage(t *testing.T, v vectorFile, name string) (Message, [32]byte) {
	t.Helper()
	for _, m := range v.Messages {
		if m.Name != name {
			continue
		}
		nonce, err := strconv.ParseUint(m.Message.Nonce, 10, 64)
		require.NoError(t, err)
		return Message{Version: m.Message.Version, SrcDomain: m.Message.SrcDomain, SrcApp: m.Message.SrcApp,
			Nonce: nonce, DstDomain: m.Message.DstDomain, DstApp: m.Message.DstApp, Payload: m.Message.Payload}, m.ID
	}
	t.Fatalf("no vector %q", name)
	return Message{}, [32]byte{}
}

func TestMessageIDMatchesTheCrossLanguageVectors(t *testing.T) {
	v := loadVectors(t)
	for _, m := range v.Messages {
		msg, id := vectorMessage(t, v, m.Name)
		require.Equal(t, id, msg.ID(), m.Name)
		require.NoError(t, msg.check(id), m.Name)
	}
	msg, id := vectorMessage(t, v, "sepolia_to_neutron")
	msg.Nonce++
	require.ErrorContains(t, msg.check(id), "does not match")
	msg.Nonce--
	msg.Version = 2
	require.ErrorContains(t, msg.check(id), "version")
}

func TestDecodeTransferVectors(t *testing.T) {
	v := loadVectors(t)
	for _, p := range v.Payloads {
		got, err := DecodeTransfer(p.Payload)
		require.NoError(t, err, p.Name)
		require.Equal(t, []byte(p.Recipient[:p.RecipientLength]), got.Recipient, p.Name)
		require.Equal(t, p.Amount, got.Amount.String(), p.Name)
		require.Equal(t, p.Fee, got.Fee.String(), p.Name)
	}
}

func TestDecodeTransferRejectsWhatTheSourceAppRejects(t *testing.T) {
	v := loadVectors(t)
	base := []byte(v.Payloads[0].Payload)
	mutate := func(f func(p []byte)) []byte {
		p := append([]byte(nil), base...)
		f(p)
		return p
	}
	word := func(p []byte, i int, n *big.Int) { copy(p[32*i:32*i+32], common.LeftPadBytes(n.Bytes(), 32)) }
	for name, p := range map[string][]byte{
		"short":                base[:127],
		"length 21":            mutate(func(p []byte) { p[31] = 21 }),
		"length above uint8":   mutate(func(p []byte) { p[30] = 1 }),
		"dirty padding":        mutate(func(p []byte) { p[63] = 1 }),
		"zero amount":          mutate(func(p []byte) { word(p, 2, big.NewInt(0)); word(p, 3, big.NewInt(0)) }),
		"amount of 2^128":      mutate(func(p []byte) { word(p, 2, new(big.Int).Lsh(big.NewInt(1), 128)) }),
		"fee above amount/100": mutate(func(p []byte) { word(p, 2, big.NewInt(1000)); word(p, 3, big.NewInt(11)) }),
	} {
		_, err := DecodeTransfer(p)
		require.Error(t, err, name)
	}
}

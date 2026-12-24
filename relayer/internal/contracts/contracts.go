// Package contracts holds the ABIs of the Sepolia contracts, generated from the Solidity
// sources by `make abi` (`make lint` fails if they drift), and the Go mirrors of the
// structs the relayer passes to them.
package contracts

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"math/big"
	"sync"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

//go:embed abi/*.json
var files embed.FS

// Contract names, as in contracts-evm/src.
const (
	Outbox                = "TesseraOutbox"
	Inbox                 = "TesseraInbox"
	TendermintLightClient = "TendermintLightClient"
	BondManager           = "BondManager"
	BridgeVault           = "BridgeVault"
	TUSDC                 = "TUSDC"
)

var (
	mu     sync.Mutex
	loaded = map[string]abi.ABI{}
)

// ABI returns a contract's parsed ABI.
func ABI(name string) (abi.ABI, error) {
	mu.Lock()
	defer mu.Unlock()
	if a, ok := loaded[name]; ok {
		return a, nil
	}
	raw, err := files.ReadFile("abi/" + name + ".json")
	if err != nil {
		return abi.ABI{}, fmt.Errorf("abi %s: %w", name, err)
	}
	a, err := abi.JSON(bytes.NewReader(raw))
	if err != nil {
		return abi.ABI{}, fmt.Errorf("abi %s: %w", name, err)
	}
	loaded[name] = a
	return a, nil
}

// MustABI is ABI for names compiled into this package; a failure is a build defect.
func MustABI(name string) abi.ABI {
	a, err := ABI(name)
	if err != nil {
		panic(err)
	}
	return a
}

// RevertError is a custom error a contract reverted with, decoded from the ABI.
type RevertError struct {
	Name string
	Args []any
}

func (e *RevertError) Error() string { return fmt.Sprintf("reverted %s%v", e.Name, e.Args) }

// IsRevert reports whether err is the named custom error.
func IsRevert(err error, name string) bool {
	var r *RevertError
	return errors.As(err, &r) && r.Name == name
}

// names are the contracts whose ABIs this package holds.
var names = []string{Outbox, Inbox, TendermintLightClient, BondManager, BridgeVault, TUSDC}

// DecodeRevert turns revert data into a RevertError using the ABI of the contract called or,
// since a revert passes through from the contracts it calls, that of any other of Tessera's.
// It returns nil when the data matches no error of any.
func DecodeRevert(a abi.ABI, data []byte) *RevertError {
	if r := decodeRevert(a, data); r != nil {
		return r
	}
	for _, name := range names {
		if r := decodeRevert(MustABI(name), data); r != nil {
			return r
		}
	}
	return nil
}

func decodeRevert(a abi.ABI, data []byte) *RevertError {
	if len(data) < 4 {
		return nil
	}
	for name, e := range a.Errors {
		if !bytes.Equal(e.ID[:4], data[:4]) {
			continue
		}
		args, err := e.Inputs.Unpack(data[4:])
		if err != nil {
			return &RevertError{Name: name}
		}
		return &RevertError{Name: name, Args: args}
	}
	return nil
}

// Message mirrors the Solidity Message struct (SPEC §4.3).
type Message struct {
	Version   uint8    `abi:"version"`
	SrcDomain [32]byte `abi:"srcDomain"`
	SrcApp    [32]byte `abi:"srcApp"`
	Nonce     uint64   `abi:"nonce"`
	DstDomain [32]byte `abi:"dstDomain"`
	DstApp    [32]byte `abi:"dstApp"`
	Payload   []byte   `abi:"payload"`
}

// InnerOp, ExistenceProof and WasmProof mirror Ics23.sol (SPEC §5.3).
type InnerOp struct {
	Prefix []byte `abi:"prefix"`
	Suffix []byte `abi:"suffix"`
}

type ExistenceProof struct {
	Key        []byte    `abi:"key"`
	Value      []byte    `abi:"value"`
	LeafPrefix []byte    `abi:"leafPrefix"`
	Path       []InnerOp `abi:"path"`
}

type WasmProof struct {
	Iavl       ExistenceProof `abi:"iavl"`
	Multistore ExistenceProof `abi:"multistore"`
}

// ConsensusState mirrors ITendermintLightClient.ConsensusState.
type ConsensusState struct {
	AppHash            [32]byte `abi:"appHash"`
	ValidatorsHash     [32]byte `abi:"validatorsHash"`
	NextValidatorsHash [32]byte `abi:"nextValidatorsHash"`
	TimestampNs        uint64   `abi:"timestampNs"`
}

// PendingHeader mirrors ITendermintLightClient.PendingHeader.
type PendingHeader struct {
	SubmissionHash [32]byte       `abi:"submissionHash"`
	Submitter      common.Address `abi:"submitter"`
	Height         uint64         `abi:"height"`
	Deadline       uint64         `abi:"deadline"`
	Epoch          uint64         `abi:"epoch"`
	State          ConsensusState `abi:"state"`
}

// The HeaderSubmission struct family mirrors ITendermintLightClient (SPEC §6.2).
type Header struct {
	ChainId            []byte      `abi:"chainId"` //nolint:revive // the Solidity field name
	Height             uint64      `abi:"height"`
	TimeSeconds        uint64      `abi:"timeSeconds"`
	TimeNanos          uint32      `abi:"timeNanos"`
	ValidatorsHash     [32]byte    `abi:"validatorsHash"`
	NextValidatorsHash [32]byte    `abi:"nextValidatorsHash"`
	AppHash            [32]byte    `abi:"appHash"`
	OtherLeaves        [8][32]byte `abi:"otherLeaves"`
}

type CommitSig struct {
	Flag        uint8  `abi:"flag"`
	TimeSeconds uint64 `abi:"timeSeconds"`
	TimeNanos   uint32 `abi:"timeNanos"`
	Signature   []byte `abi:"signature"`
}

type Commit struct {
	Round      uint32      `abi:"round"`
	BlockHash  [32]byte    `abi:"blockHash"`
	PartsTotal uint32      `abi:"partsTotal"`
	PartsHash  [32]byte    `abi:"partsHash"`
	Signatures []CommitSig `abi:"signatures"`
}

type Validator struct {
	PubKey [32]byte `abi:"pubKey"`
	Power  uint64   `abi:"power"`
}

type HeaderSubmission struct {
	Header            Header      `abi:"header"`
	Commit            Commit      `abi:"commit"`
	Validators        []Validator `abi:"validators"`
	TrustedValidators []Validator `abi:"trustedValidators"`
	TrustedIndex      []*big.Int  `abi:"trustedIndex"`
}

// NoTrustedIndex marks a signature whose key is not in the trusted set.
var NoTrustedIndex = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))

// submitHeaderArgs are the inputs of submitHeader: (uint64 trustedHeight, HeaderSubmission sub).
func submitHeaderArgs() abi.Arguments {
	return MustABI(TendermintLightClient).Methods["submitHeader"].Inputs
}

// EncodeSubmission is abi.encode(trustedHeight, sub): the preimage of a pending header's
// submissionHash and the payload of its SubmissionPublished event.
func EncodeSubmission(trustedHeight uint64, sub HeaderSubmission) ([]byte, error) {
	return submitHeaderArgs().Pack(trustedHeight, sub)
}

// DecodeSubmission reverses EncodeSubmission.
func DecodeSubmission(data []byte) (uint64, HeaderSubmission, error) {
	vals, err := submitHeaderArgs().Unpack(data)
	if err != nil {
		return 0, HeaderSubmission{}, fmt.Errorf("decode submission: %w", err)
	}
	if len(vals) != 2 {
		return 0, HeaderSubmission{}, errors.New("decode submission: wrong arity")
	}
	trusted, ok := vals[0].(uint64)
	if !ok {
		return 0, HeaderSubmission{}, errors.New("decode submission: trusted height")
	}
	sub, err := Convert[HeaderSubmission](vals[1])
	if err != nil {
		return 0, HeaderSubmission{}, fmt.Errorf("decode submission: %w", err)
	}
	return trusted, sub, nil
}

// Convert copies an ABI-unpacked value (an anonymous struct go-ethereum builds from the
// ABI) into its named Go mirror. A mismatch means the mirror and the ABI disagree, which
// is reported as an error rather than go-ethereum's panic.
func Convert[T any](v any) (out T, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("abi value does not fit %T: %v", out, r)
		}
	}()
	return *abi.ConvertType(v, new(T)).(*T), nil
}

// CommitmentSlot is the storage slot of commitments[id] in TesseraOutbox: the ERC-7201
// namespace's first member is the mapping, so the slot is keccak256(id ‖ location)
// (SPEC §5.1, pinned by test-vectors/messages.json).
func CommitmentSlot(id [32]byte) common.Hash {
	location := common.HexToHash("0x4b64ee5fb91616de713c69291232571dc49e68e781e8e6926d50f69c030d5300")
	return common.BytesToHash(keccak(id[:], location[:]))
}

func keccak(parts ...[]byte) []byte { return crypto.Keccak256(parts...) }

// Package report sends the website a signed account of what this relayer runs and how far
// its indexer has synced. The website accepts it only from an address that holds a bond in
// BondManager, so the console's relayer list cannot be filled by anyone without one.
//
// The report is EIP-712 typed data whose domain names the deployment's BondManager, so a
// signature for one deployment is no good on another. The website refuses a report that is
// not newer than the last one it stored, or issued more than a few minutes from its clock.
package report

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/common/math"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/signer/core/apitypes"
)

// Path is where the website takes reports, relative to TESSERA_REPORT_URL.
const Path = "/api/v1/network/reports"

// DomainName and DomainVersion are the EIP-712 domain; the website uses the same values.
const (
	DomainName    = "Tessera Relayer Report"
	DomainVersion = "1"
)

// Report is the signed body. Heights are zero when this process runs no indexer.
type Report struct {
	Operator       string   `json:"operator"`
	Roles          []string `json:"roles"`
	Version        string   `json:"version"`
	NeutronAddress string   `json:"neutronAddress"` // bech32, or "" without a Neutron key
	SepoliaBlock   uint64   `json:"sepoliaBlock"`
	NeutronHeight  uint64   `json:"neutronHeight"`
	IssuedAt       uint64   `json:"issuedAt"` // unix seconds
}

// Envelope is what is posted.
type Envelope struct {
	Network   string `json:"network"`
	Report    Report `json:"report"`
	Signer    string `json:"signer"`
	Signature string `json:"signature"`
}

// Domain binds a report to one deployment.
type Domain struct {
	ChainID     uint64
	BondManager common.Address
}

// TypedData is the EIP-712 document for r.
func TypedData(d Domain, r Report) apitypes.TypedData {
	roles := make([]interface{}, len(r.Roles))
	for i, s := range r.Roles {
		roles[i] = s
	}
	return apitypes.TypedData{
		Types: apitypes.Types{
			"EIP712Domain": {
				{Name: "name", Type: "string"}, {Name: "version", Type: "string"},
				{Name: "chainId", Type: "uint256"}, {Name: "verifyingContract", Type: "address"},
			},
			"RelayerReport": {
				{Name: "operator", Type: "string"}, {Name: "roles", Type: "string[]"},
				{Name: "version", Type: "string"}, {Name: "neutronAddress", Type: "string"},
				{Name: "sepoliaBlock", Type: "uint64"}, {Name: "neutronHeight", Type: "uint64"},
				{Name: "issuedAt", Type: "uint64"},
			},
		},
		PrimaryType: "RelayerReport",
		Domain: apitypes.TypedDataDomain{
			Name: DomainName, Version: DomainVersion,
			ChainId:           math.NewHexOrDecimal256(new(big.Int).SetUint64(d.ChainID).Int64()),
			VerifyingContract: d.BondManager.Hex(),
		},
		Message: apitypes.TypedDataMessage{
			"operator": r.Operator, "roles": roles, "version": r.Version,
			"neutronAddress": r.NeutronAddress,
			"sepoliaBlock":   new(big.Int).SetUint64(r.SepoliaBlock),
			"neutronHeight":  new(big.Int).SetUint64(r.NeutronHeight),
			"issuedAt":       new(big.Int).SetUint64(r.IssuedAt),
		},
	}
}

// Sign returns the 65-byte signature (v = 27/28, as wallets produce) over r's EIP-712 hash.
func Sign(key *ecdsa.PrivateKey, d Domain, r Report) ([]byte, error) {
	hash, _, err := apitypes.TypedDataAndHash(TypedData(d, r))
	if err != nil {
		return nil, fmt.Errorf("hash report: %w", err)
	}
	sig, err := crypto.Sign(hash, key)
	if err != nil {
		return nil, fmt.Errorf("sign report: %w", err)
	}
	sig[64] += 27
	return sig, nil
}

// Sender posts reports for one relayer.
type Sender struct {
	endpoint string
	network  string
	key      *ecdsa.PrivateKey
	domain   Domain
	client   *http.Client
}

// requestTimeout bounds one post. A failed post is not retried: the next one replaces it.
const requestTimeout = 10 * time.Second

// NewSender parses the key and the website's base URL (already validated by config).
func NewSender(baseURL, network, hexKey string, d Domain) (*Sender, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, errors.New("report URL is not a valid URL")
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + Path
	key, err := crypto.HexToECDSA(strings.TrimPrefix(hexKey, "0x"))
	if err != nil {
		return nil, errors.New("RELAYER_EVM_PRIVATE_KEY is not a valid secp256k1 key")
	}
	return &Sender{endpoint: u.String(), network: network, key: key, domain: d,
		client: &http.Client{Timeout: requestTimeout}}, nil
}

// Address is the signer, the bonded account the website checks.
func (s *Sender) Address() common.Address { return crypto.PubkeyToAddress(s.key.PublicKey) }

// Endpoint is the URL reports go to.
func (s *Sender) Endpoint() string { return s.endpoint }

// Error is a report the website refused, with its error code.
type Error struct {
	Status int
	Code   string
	Msg    string
}

func (e *Error) Error() string {
	return fmt.Sprintf("website refused the report: %d %s: %s", e.Status, e.Code, e.Msg)
}

// Send signs r, stamped now, and posts it.
func (s *Sender) Send(ctx context.Context, r Report, now time.Time) error {
	r.IssuedAt = uint64(now.Unix())
	sig, err := Sign(s.key, s.domain, r)
	if err != nil {
		return err
	}
	body, err := json.Marshal(Envelope{Network: s.network, Report: r, Signer: s.Address().Hex(), Signature: hexutil.Encode(sig)})
	if err != nil {
		return fmt.Errorf("encode report: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build report request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		// The URL may carry nothing secret, but keep errors to the host anyway.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("post report: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 == 2 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil
	}
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	// A body that is not the website's error envelope still leaves the status to report.
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&env); err != nil {
		env.Error.Message = "unreadable error body"
	}
	return &Error{Status: resp.StatusCode, Code: env.Error.Code, Msg: env.Error.Message}
}

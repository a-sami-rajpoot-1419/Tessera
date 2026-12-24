// Package config loads the relayer's configuration from the environment and validates
// all of it at startup. A missing or malformed value stops the process with every
// problem listed; nothing falls back to a default that could point at the wrong place.
package config

import (
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Env is the deployment profile. Only devnet may use plaintext or loopback endpoints.
type Env string

const (
	Devnet  Env = "devnet"
	Testnet Env = "testnet"
)

// Role is one of the relayer's loops (SPEC §9.1).
type Role string

const (
	RoleIndexer     Role = "indexer"
	RoleHeaderRelay Role = "header-relay"
	RoleWatcher     Role = "watcher"
	RoleEthUpdater  Role = "eth-updater"
	RoleExecutor    Role = "executor"
)

// AllRoles lists the roles in the order they start.
var AllRoles = []Role{RoleIndexer, RoleHeaderRelay, RoleWatcher, RoleEthUpdater, RoleExecutor}

// Which roles need which secrets and endpoints. A role is refused at startup when one of
// its values is missing, rather than failing on its first transaction.
var (
	needsEVMKey     = []Role{RoleHeaderRelay, RoleWatcher, RoleExecutor}
	needsNeutronKey = []Role{RoleEthUpdater, RoleExecutor}
	needsBeacon     = []Role{RoleEthUpdater}
)

// Config is everything the relayer reads from its environment.
type Config struct {
	Env            Env
	Network        string // deployments/<Network>.json
	DeploymentsDir string
	Operator       string // this process's name in the relayers table
	HTTPAddr       string // /healthz, /readyz, /metrics
	SepoliaRPC     string
	NeutronRPC     string // CometBFT RPC
	DatabaseURL    string // the tessera_relayer login
	Roles          []Role
	PollInterval   time.Duration

	// Role-specific; empty when no enabled role needs them. Never logged.
	EVMKey          string // RELAYER_EVM_PRIVATE_KEY: hex secp256k1 key that sends Sepolia txs
	NeutronMnemonic string // RELAYER_NEUTRON_MNEMONIC: BIP-39 phrase of the Neutron account
	BeaconURL       string // SEPOLIA_BEACON_URL: beacon API with the light-client endpoints

	// MinFee is TESSERA_MIN_FEE: optional, in tUSDC base units. The executor leaves messages
	// that pay less alone; nil delivers every message.
	MinFee *big.Int

	// ReportURL is TESSERA_REPORT_URL: optional. When set, the relayer also sends a signed
	// report of its roles and sync to that website's /api/v1/network/reports, signed with
	// EVMKey (which it then requires).
	ReportURL string
}

// Has reports whether a role is enabled.
func (c *Config) Has(r Role) bool { return slices.Contains(c.Roles, r) }

func (c *Config) needs(rs []Role) bool {
	return slices.ContainsFunc(rs, c.Has)
}

var evmKey = regexp.MustCompile(`^(0x)?[0-9a-fA-F]{64}$`)

var (
	operatorName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	networkName  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
)

// Bounds on the poll interval: below the floor hammers free RPC tiers, above the ceiling
// the index lags further than a challenge window.
const (
	minPollInterval = time.Second
	maxPollInterval = 5 * time.Minute
)

// Load reads the environment through getenv (os.Getenv in production) and validates it.
// roles comes from the --roles flag.
func Load(getenv func(string) string, roles string) (*Config, error) {
	var errs []error
	req := func(key string) string {
		v := strings.TrimSpace(getenv(key))
		if v == "" {
			errs = append(errs, fmt.Errorf("%s is not set", key))
		}
		return v
	}
	c := &Config{
		Env:            Env(req("TESSERA_ENV")),
		Network:        req("TESSERA_NETWORK"),
		DeploymentsDir: req("TESSERA_DEPLOYMENTS_DIR"),
		Operator:       req("TESSERA_OPERATOR"),
		HTTPAddr:       req("TESSERA_HTTP_ADDR"),
		SepoliaRPC:     req("SEPOLIA_RPC_URL"),
		NeutronRPC:     req("NEUTRON_RPC_URL"),
		DatabaseURL:    req("TESSERA_DATABASE_URL"),
	}
	if p := req("TESSERA_POLL_INTERVAL"); p != "" {
		d, err := time.ParseDuration(p)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("TESSERA_POLL_INTERVAL: %w", err))
		case d < minPollInterval || d > maxPollInterval:
			errs = append(errs, fmt.Errorf("TESSERA_POLL_INTERVAL must be between %s and %s", minPollInterval, maxPollInterval))
		default:
			c.PollInterval = d
		}
	}

	if f := strings.TrimSpace(getenv("TESSERA_MIN_FEE")); f != "" {
		fee, ok := new(big.Int).SetString(f, 10)
		if !ok || fee.Sign() < 0 {
			errs = append(errs, errors.New("TESSERA_MIN_FEE must be a whole number of tUSDC base units"))
		}
		c.MinFee = fee
	}

	if c.Env != "" && c.Env != Devnet && c.Env != Testnet {
		errs = append(errs, fmt.Errorf("TESSERA_ENV must be %q or %q", Devnet, Testnet))
	}
	if c.Network != "" && !networkName.MatchString(c.Network) {
		errs = append(errs, fmt.Errorf("TESSERA_NETWORK must match %s", networkName))
	}
	if c.Operator != "" && !operatorName.MatchString(c.Operator) {
		errs = append(errs, fmt.Errorf("TESSERA_OPERATOR must match %s", operatorName))
	}
	if c.HTTPAddr != "" {
		if _, port, err := net.SplitHostPort(c.HTTPAddr); err != nil || port == "" {
			errs = append(errs, errors.New("TESSERA_HTTP_ADDR must be host:port"))
		}
	}
	for key, raw := range map[string]string{"SEPOLIA_RPC_URL": c.SepoliaRPC, "NEUTRON_RPC_URL": c.NeutronRPC} {
		if raw != "" {
			if err := checkEndpoint(c.Env, raw, "http", "https"); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", key, err))
			}
		}
	}
	if c.DatabaseURL != "" {
		if err := checkEndpoint(c.Env, c.DatabaseURL, "postgres", "postgresql"); err != nil {
			errs = append(errs, fmt.Errorf("TESSERA_DATABASE_URL: %w", err))
		}
	}

	parsed, err := ParseRoles(roles)
	if err != nil {
		errs = append(errs, err)
	}
	c.Roles = parsed
	c.ReportURL = getenv("TESSERA_REPORT_URL")
	if c.ReportURL != "" {
		if err := checkEndpoint(c.Env, c.ReportURL, "http", "https"); err != nil {
			errs = append(errs, fmt.Errorf("TESSERA_REPORT_URL: %w", err))
		}
	}
	if c.needs(needsEVMKey) || c.ReportURL != "" {
		c.EVMKey = req("RELAYER_EVM_PRIVATE_KEY")
		if c.EVMKey != "" && !evmKey.MatchString(c.EVMKey) {
			errs = append(errs, errors.New("RELAYER_EVM_PRIVATE_KEY must be 32 bytes of hex"))
		}
	}
	if c.needs(needsNeutronKey) {
		c.NeutronMnemonic = req("RELAYER_NEUTRON_MNEMONIC")
		if n := len(strings.Fields(c.NeutronMnemonic)); c.NeutronMnemonic != "" && n != 12 && n != 24 {
			errs = append(errs, errors.New("RELAYER_NEUTRON_MNEMONIC must have 12 or 24 words"))
		}
	}
	if c.needs(needsBeacon) {
		c.BeaconURL = req("SEPOLIA_BEACON_URL")
		if c.BeaconURL != "" {
			if err := checkEndpoint(c.Env, c.BeaconURL, "http", "https"); err != nil {
				errs = append(errs, fmt.Errorf("SEPOLIA_BEACON_URL: %w", err))
			}
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return c, nil
}

// ParseRoles parses a comma-separated --roles value.
func ParseRoles(s string) ([]Role, error) {
	var out []Role
	for _, part := range strings.Split(s, ",") {
		r := Role(strings.TrimSpace(part))
		switch {
		case r == "":
			continue
		case !slices.Contains(AllRoles, r):
			return nil, fmt.Errorf("unknown role %q (roles: %s)", r, joinRoles(AllRoles))
		case slices.Contains(out, r):
			return nil, fmt.Errorf("role %q is listed twice", r)
		}
		out = append(out, r)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("--roles is empty (roles: %s)", joinRoles(AllRoles))
	}
	return out, nil
}

func joinRoles(rs []Role) string {
	s := make([]string, len(rs))
	for i, r := range rs {
		s[i] = string(r)
	}
	return strings.Join(s, ", ")
}

// checkEndpoint validates a URL without ever putting it, or its credentials, in an error.
// Outside devnet it must use TLS and must not point at this machine.
func checkEndpoint(env Env, raw string, schemes ...string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("not a valid URL")
	}
	if !slices.Contains(schemes, u.Scheme) {
		return fmt.Errorf("scheme must be one of %s", strings.Join(schemes, ", "))
	}
	if env == Devnet {
		return nil
	}
	host := u.Hostname()
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return fmt.Errorf("a %s deployment must not use a local endpoint", env)
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return fmt.Errorf("a %s deployment must not use a local endpoint", env)
	}
	switch u.Scheme {
	case "http":
		return fmt.Errorf("a %s deployment must use https", env)
	case "postgres", "postgresql":
		if mode := u.Query().Get("sslmode"); mode != "require" && mode != "verify-ca" && mode != "verify-full" {
			return fmt.Errorf("a %s deployment must set sslmode=require or stricter", env)
		}
	}
	return nil
}

// FromEnv is Load with the process environment.
func FromEnv(roles string) (*Config, error) { return Load(os.Getenv, roles) }

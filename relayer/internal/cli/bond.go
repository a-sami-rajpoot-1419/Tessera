package cli

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"os"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/spf13/cobra"
	"github.com/tessera-bridge/tessera/internal/chains/evm"
	"github.com/tessera-bridge/tessera/internal/contracts"
	"github.com/tessera-bridge/tessera/internal/deployments"
)

// bondAccount mirrors BondManager.Account.
type bondAccount struct {
	Balance        *big.Int `abi:"balance"`
	Locked         *big.Int `abi:"locked"`
	Withdrawing    *big.Int `abi:"withdrawing"`
	WithdrawableAt uint64   `abi:"withdrawableAt"`
}

// newBondCmd manages the header-relay's bond in BondManager (SPEC §9): each header it
// submits locks minBond until the header is finalized or rejected.
func newBondCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "bond",
		Short: "Show or manage this operator's bond",
		Long: `Uses $TESSERA_DEPLOYMENTS_DIR/$TESSERA_NETWORK.json, SEPOLIA_RPC_URL and the key in
RELAYER_EVM_PRIVATE_KEY. Amounts are in wei.`,
	}
	cmd.AddCommand(
		&cobra.Command{Use: "status", Short: "Show the bond", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			return withBond(cmd, func(b *bondHandle) error { return b.status(cmd) })
		}},
		bondTx("deposit", "Deposit --wei into the bond", true),
		bondTx("request-withdrawal", "Start the withdrawal delay for --wei", true),
		bondTx("cancel-withdrawal", "Return the amount being withdrawn to the bond", false),
		bondTx("withdraw", "Withdraw the requested amount once the delay has passed", false),
	)
	return cmd
}

// bondTx is a subcommand that sends one BondManager transaction.
func bondTx(use, short string, takesAmount bool) *cobra.Command {
	method := map[string]string{
		"deposit": "deposit", "request-withdrawal": "requestWithdrawal",
		"cancel-withdrawal": "cancelWithdrawal", "withdraw": "withdraw",
	}[use]
	var wei string
	cmd := &cobra.Command{Use: use, Short: short, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		var value *big.Int
		var args []any
		if takesAmount {
			v, ok := new(big.Int).SetString(wei, 10)
			if !ok || v.Sign() <= 0 {
				return errors.New("--wei must be a positive integer")
			}
			if method == "deposit" {
				value = v
			} else {
				args = append(args, v)
			}
		}
		return withBond(cmd, func(b *bondHandle) error {
			rcpt, err := b.sender.Send(cmd.Context(), b.addr, contracts.MustABI(contracts.BondManager), value, method, args...)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s: tx %s in block %s\n", method, rcpt.TxHash, rcpt.BlockNumber)
			return b.status(cmd)
		})
	}}
	if takesAmount {
		cmd.Flags().StringVar(&wei, "wei", "", "amount in wei")
	}
	return cmd
}

type bondHandle struct {
	sender *evm.Sender
	addr   common.Address
}

func withBond(cmd *cobra.Command, fn func(*bondHandle) error) error {
	var vals [4]string
	for i, k := range []string{"TESSERA_DEPLOYMENTS_DIR", "TESSERA_NETWORK", "SEPOLIA_RPC_URL", "RELAYER_EVM_PRIVATE_KEY"} {
		if vals[i] = os.Getenv(k); vals[i] == "" {
			return fmt.Errorf("%s is not set", k)
		}
	}
	dep, err := deployments.Load(vals[0], vals[1])
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), startupTimeout)
	defer cancel()
	sep, err := evm.Dial(ctx, vals[2], dep.Sepolia.ChainID)
	if err != nil {
		return err
	}
	defer sep.Close()
	sender, err := sep.NewSender(vals[3])
	if err != nil {
		return err
	}
	return fn(&bondHandle{sender: sender, addr: dep.Sepolia.Contracts.BondManager})
}

func (b *bondHandle) status(cmd *cobra.Command) error {
	a := contracts.MustABI(contracts.BondManager)
	c := b.sender.Client()
	out, err := c.Call(cmd.Context(), b.addr, a, "accountOf", b.sender.Address())
	if err != nil {
		return err
	}
	acct, err := contracts.Convert[bondAccount](out[0])
	if err != nil {
		return err
	}
	read := func(method string, args ...any) (*big.Int, error) {
		out, err := c.Call(cmd.Context(), b.addr, a, method, args...)
		if err != nil {
			return nil, err
		}
		return contracts.Convert[*big.Int](out[0])
	}
	avail, err := read("available", b.sender.Address())
	if err != nil {
		return err
	}
	minBond, err := read("minBond")
	if err != nil {
		return err
	}
	w := cmd.OutOrStdout()
	fmt.Fprintf(w, "operator     %s\nbond manager %s\n", b.sender.Address(), b.addr)
	fmt.Fprintf(w, "balance      %s wei\nlocked       %s wei\nwithdrawing  %s wei\navailable    %s wei\n",
		acct.Balance, acct.Locked, acct.Withdrawing, avail)
	if acct.WithdrawableAt != 0 {
		fmt.Fprintf(w, "withdrawable %s\n", time.Unix(int64(acct.WithdrawableAt), 0).UTC().Format(time.RFC3339)) // #nosec G115
	}
	fmt.Fprintf(w, "min bond     %s wei (one pending header locks this much; free bond allows %s headers)\n",
		minBond, new(big.Int).Quo(avail, minBond))
	return nil
}

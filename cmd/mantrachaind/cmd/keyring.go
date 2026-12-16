package cmd

import (
	"bufio"

	"github.com/MANTRA-Chain/mantrachain/v8/app"
	"github.com/cosmos/cosmos-sdk/client"
	sdkhd "github.com/cosmos/cosmos-sdk/crypto/hd"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	ethermintclient "github.com/cosmos/evm/client"
	clientkeys "github.com/cosmos/evm/client/keys"
	evmhd "github.com/cosmos/evm/crypto/hd"
	"github.com/spf13/cobra"
)

// mlDsa65KeyringOption adds the sdk's ML-DSA-65 (FIPS 204) post-quantum
// algorithm to the keyring's algorithms, after the ones evmhd.EthSecp256k1Option
// sets, so `keys add --key-type ml_dsa_65` creates an account that signs
// cosmos txs with ML-DSA-65. Such an account cannot sign EVM txs, which are
// ECDSA by design. Ledger devices keep evm's algorithms.
func mlDsa65KeyringOption() keyring.Option {
	return func(options *keyring.Options) {
		algos := make(keyring.SigningAlgoList, 0, len(options.SupportedAlgos)+1)
		algos = append(algos, options.SupportedAlgos...)
		algos = append(algos, sdkhd.MlDsa65)
		options.SupportedAlgos = algos
	}
}

// keyringOptions are the options of the CLI keyring: evm's algorithms, as
// before, plus ML-DSA-65.
func keyringOptions() []keyring.Option {
	return []keyring.Option{evmhd.EthSecp256k1Option(), mlDsa65KeyringOption()}
}

// keyCommands are evm's key commands, eth_secp256k1 by default, with an add
// command that also creates ML-DSA-65 keys: evm's sets its own keyring
// options, which leave ML-DSA-65 out.
func keyCommands() *cobra.Command {
	cmd := ethermintclient.KeyCommands(app.DefaultNodeHome, true)
	for _, sub := range cmd.Commands() {
		if sub.Name() == "add" {
			sub.RunE = runAddCmd
		}
	}
	return cmd
}

// runAddCmd is evm's, with keyringOptions.
func runAddCmd(cmd *cobra.Command, args []string) error {
	clientCtx := client.GetClientContextFromCmd(cmd).WithKeyringOptions(keyringOptions()...)
	clientCtx, err := client.ReadPersistentCommandFlags(clientCtx, cmd.Flags())
	if err != nil {
		return err
	}
	return clientkeys.RunAddCmd(clientCtx, cmd, args, bufio.NewReader(clientCtx.Input))
}

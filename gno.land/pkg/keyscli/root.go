// Dedicated to my love, Lexi.
package keyscli

import (
	"encoding/base64"

	"github.com/gnolang/gno/gno.land/pkg/gnoland/ugnot"
	"github.com/gnolang/gno/gno.land/pkg/sdk/vm"
	"github.com/gnolang/gno/gnovm/stdlibs/chain"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	ctypes "github.com/gnolang/gno/tm2/pkg/bft/rpc/core/types"
	"github.com/gnolang/gno/tm2/pkg/commands"
	"github.com/gnolang/gno/tm2/pkg/crypto/keys/client"
	"github.com/gnolang/gno/tm2/pkg/std"

	"github.com/peterbourgon/ff/v3"
	"github.com/peterbourgon/ff/v3/fftoml"
)

func NewRootCmd(io commands.IO, base client.BaseOptions) *commands.Command {
	cfg := &client.BaseCfg{
		BaseOptions: base,
	}

	cmd := commands.NewCommand(
		commands.Metadata{
			ShortUsage: "<subcommand> [flags] [<arg>...]",
			LongHelp:   "gno.land keychain & client",
			Options: []ff.Option{
				ff.WithConfigFileFlag("config"),
				ff.WithConfigFileParser(fftoml.Parser),
			},
		},
		cfg,
		commands.HelpExec,
	)

	// OnTxSuccess is used whenever we broadcast a transaction
	cfg.OnTxSuccess = PrintTxSuccess
	// OnTxFailure prints metrics (gas, storage, etc.) when a tx fails.
	cfg.OnTxFailure = PrintTxMetrics
	cmd.AddSubCommands(
		client.NewAddCmd(cfg, io),
		client.NewDeleteCmd(cfg, io),
		client.NewRotateCmd(cfg, io),
		client.NewGenerateCmd(cfg, io),
		client.NewExportCmd(cfg, io),
		client.NewImportCmd(cfg, io),
		client.NewListCmd(cfg, io),
		client.NewSignCmd(cfg, io),
		client.NewSignDataCmd(cfg, io),
		client.NewVerifyDataCmd(cfg, io),
		client.NewVerifyCmd(cfg, io),
		client.NewQueryCmd(cfg, io),
		client.NewBroadcastCmd(cfg, io),
		client.NewMultisignCmd(cfg, io),
		client.NewVersionCmd(cfg, io),

		// Custom MakeTX command
		NewMakeTxCmd(cfg, io),
	)

	return cmd
}

// PrintTxSuccess prints the transaction result to io. If the events has storage deposit
// info then also print it with the total transaction cost.
func PrintTxSuccess(io commands.IO, tx std.Tx, res *ctypes.ResultBroadcastTxCommit) {
	io.Println(string(res.DeliverTx.Data))
	io.Println("OK!")
	PrintTxMetrics(io, tx, res)
}

// PrintTxMetrics prints common tx metrics (gas, storage, events, info, hash).
// This is used for both success and failure cases so users always see the
// relevant numbers.
func PrintTxMetrics(io commands.IO, tx std.Tx, res *ctypes.ResultBroadcastTxCommit) {
	io.Println("GAS WANTED:", res.DeliverTx.GasWanted)
	io.Println("GAS USED:  ", res.DeliverTx.GasUsed)
	io.Println("HEIGHT:    ", res.Height)
	if bytesDelta, coinsDelta, hasStorageEvents := GetStorageInfo(res.DeliverTx.Events); hasStorageEvents {
		io.Printfln("STORAGE DELTA:  %d bytes", bytesDelta)
		if coinsDelta.IsAllPositive() || coinsDelta.IsZero() {
			io.Println("STORAGE FEE:   ", formatCost(coinsDelta))
		} else {
			// NOTE: there is edge cases where coinsDelta can be a mixture of positive and negative coins.
			// For example if the keeper respects the storage price param denom and a tx contains a storage cost param change message sandwiched by storage movement messages.
			// These will fall in this case and print confusing information but it's so rare that we don't
			// really care about this possibility here.
			io.Println("STORAGE REFUND:", std.Coins{}.SubUnsafe(coinsDelta))
		}
		if sponsored := GetSponsoredStorage(res.DeliverTx.Events); !sponsored.IsZero() {
			io.Println("SPONSORED STORAGE:", sponsored)
		}
		io.Printfln("TOTAL TX COST:  %s", formatCost(coinsDelta.AddUnsafe(std.Coins{tx.Fee.GasFee})))
	}
	io.Println("EVENTS:    ", string(res.DeliverTx.EncodeEvents()))
	io.Println("INFO:      ", res.DeliverTx.Info)
	io.Println("TX HASH:   ", base64.StdEncoding.EncodeToString(res.Hash))
	for _, msg := range tx.Msgs {
		if addPkg, ok := msg.(vm.MsgAddPackage); ok {
			io.Println("PKGPATH:   ", addPkg.Package.Path)
		}
	}
}

// GetStorageInfo searches events for StorageDepositEvent or StorageUnlockEvent
// and returns the bytes delta and the signer's coins delta. The coins delta
// omits RefundWithheld, deposits a realm paid through PayStorage, and refunds
// returned to that realm; the bytes delta counts them all.
func GetStorageInfo(events []abci.Event) (int64, std.Coins, bool) {
	var (
		bytesDelta int64
		coinsDelta std.Coins
		hasEvents  bool
	)

	for _, event := range events {
		switch storageEvent := event.(type) {
		case chain.StorageDepositEvent:
			bytesDelta += storageEvent.BytesDelta
			if storageEvent.Payer == "" {
				coinsDelta = coinsDelta.AddUnsafe(std.Coins{storageEvent.FeeDelta})
			}
			hasEvents = true
		case chain.StorageUnlockEvent:
			bytesDelta += storageEvent.BytesDelta
			if !storageEvent.RefundWithheld {
				refund := storageEvent.FeeRefund
				if storageEvent.SponsorRefund != nil {
					refund.Amount -= storageEvent.SponsorRefund.Amount
				}
				if refund.Amount > 0 {
					coinsDelta = coinsDelta.SubUnsafe(std.Coins{refund})
				}
			}
			hasEvents = true
		}
	}

	return bytesDelta, coinsDelta, hasEvents
}

// formatCost prints coins, or 0ugnot for none (a fully sponsored tx), rather
// than an empty string. Storage is priced in ugnot.
func formatCost(c std.Coins) string {
	if c.IsZero() {
		return "0" + ugnot.Denom
	}
	return c.String()
}

// GetSponsoredStorage returns what realms paid, net of what they got back, for
// storage deposits in events through runtime.PayStorage.
func GetSponsoredStorage(events []abci.Event) std.Coins {
	var sponsored std.Coins
	for _, event := range events {
		switch storageEvent := event.(type) {
		case chain.StorageDepositEvent:
			if storageEvent.Payer != "" {
				sponsored = sponsored.AddUnsafe(std.Coins{storageEvent.FeeDelta})
			}
		case chain.StorageUnlockEvent:
			if storageEvent.SponsorRefund != nil {
				sponsored = sponsored.SubUnsafe(std.Coins{*storageEvent.SponsorRefund})
			}
		}
	}
	return sponsored
}

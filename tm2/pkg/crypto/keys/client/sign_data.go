package client

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/gnolang/gno/tm2/pkg/commands"
	"github.com/gnolang/gno/tm2/pkg/crypto/keys"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1"
	"github.com/gnolang/gno/tm2/pkg/std"
)

type SignDataCfg struct {
	RootCfg *BaseCfg

	ChainID        string
	Origin         string
	Purpose        string
	Data           string
	DataPath       string
	OutputDocument string
}

func NewSignDataCmd(rootCfg *BaseCfg, io commands.IO) *commands.Command {
	cfg := &SignDataCfg{
		RootCfg: rootCfg,
	}

	return commands.NewCommand(
		commands.Metadata{
			Name:       "sign-data",
			ShortUsage: "sign-data [flags] <key-name or address>",
			ShortHelp:  "signs a text to prove control of the key's address, off-chain",
			LongHelp: `Signs a text, typically a challenge handed out by a service, to prove that the
key's address is yours. The signed document is ADR-036's sign/MsgSignData,
bound to -chainid, -origin and -purpose: it is not a transaction, and can never be
broadcast as one.

A proof signs you in wherever -origin says. Copy the origin from the address bar
of the site that asks, never from the command or the text it gives you, and sign
nothing if the two differ.

The output is the proof, as JSON: the signed document, the public key and the
signature. Check it with gnokey verify-data, or with
std.VerifySignDataProof.`,
		},
		cfg,
		func(_ context.Context, args []string) error {
			return execSignData(cfg, args, io)
		},
	)
}

func (c *SignDataCfg) RegisterFlags(fs *flag.FlagSet) {
	fs.StringVar(
		&c.ChainID,
		"chainid",
		"",
		"the ID of the chain the proof is for (required)",
	)

	fs.StringVar(
		&c.Origin,
		"origin",
		"",
		"the site that asks for the proof, copied from your browser's address bar, as scheme://host[:port] such as https://gno.land (required)",
	)

	fs.StringVar(
		&c.Purpose,
		"purpose",
		"",
		"what the proof is for, as the service names it (required)",
	)

	fs.StringVar(
		&c.Data,
		"data",
		"",
		"the text to sign",
	)

	fs.StringVar(
		&c.DataPath,
		"data-path",
		"",
		"path to a file holding the text to sign, signed as it is (instead of -data)",
	)

	fs.StringVar(
		&c.OutputDocument,
		"output-document",
		"",
		"the file to save the proof to. If empty, prints it",
	)
}

// checkProofScope checks that the chain, the service and the use a proof is for
// are all given.
func checkProofScope(chainID, origin, purpose string) error {
	switch {
	case chainID == "":
		return errors.New("-chainid is required: a proof is only good on the chain it names")
	case origin == "" || purpose == "":
		return errors.New("-origin and -purpose are required: a proof is only good for the service and the use it names")
	}

	return nil
}

// readSignDataText returns the text given with -data, or read as it is from
// -data-path.
func readSignDataText(data, dataPath string) (string, error) {
	switch {
	case data != "" && dataPath != "":
		return "", errors.New("give the data with -data or -data-path, not both")
	case dataPath != "":
		raw, err := os.ReadFile(dataPath)
		if err != nil {
			return "", fmt.Errorf("unable to read data file, %w", err)
		}
		return string(raw), nil
	case data == "":
		return "", errors.New("no data: give it with -data or -data-path")
	}

	return data, nil
}

// showSignedData prints what d says on stderr, for the user to read before
// signing. %q shows the text's invisible and bidirectional characters as
// escapes; the other fields hold ASCII only.
func showSignedData(d std.SignedData, io commands.IO) {
	io.ErrPrintln("Signing a proof, off-chain (nothing is sent to the chain):")
	io.ErrPrintfln("  Origin:  %s", d.Origin)
	io.ErrPrintfln("  Purpose: %s", d.Purpose)
	io.ErrPrintfln("  Chain:   %s", d.ChainID)
	io.ErrPrintfln("  Address: %s", d.Signer)
	io.ErrPrintfln("  Text:    %q", d.Data)
}

func execSignData(cfg *SignDataCfg, args []string, io commands.IO) error {
	// Make sure the key name is provided
	if len(args) != 1 {
		return flag.ErrHelp
	}

	if err := checkProofScope(cfg.ChainID, cfg.Origin, cfg.Purpose); err != nil {
		return err
	}

	data, err := readSignDataText(cfg.Data, cfg.DataPath)
	if err != nil {
		return err
	}

	// Load the keybase
	kb, err := keys.NewKeyBaseFromDir(cfg.RootCfg.Home)
	if err != nil {
		return fmt.Errorf("unable to load keybase, %w", err)
	}

	// Fetch the key info from the keybase
	info, err := kb.GetByNameOrAddress(args[0])
	if err != nil {
		return fmt.Errorf("unable to get key from keybase, %w", err)
	}

	pub, ok := info.GetPubKey().(secp256k1.PubKeySecp256k1)
	if !ok {
		return fmt.Errorf("sign-data needs a secp256k1 key, %s is a %T", args[0], info.GetPubKey())
	}

	toSign := std.SignedData{
		ChainID: cfg.ChainID,
		Origin:  cfg.Origin,
		Purpose: cfg.Purpose,
		Signer:  info.GetAddress(),
		Data:    data,
	}
	payload, err := std.SignDataPayload(toSign)
	if err != nil {
		return err
	}

	if !cfg.RootCfg.Quiet {
		showSignedData(toSign, io)
	}

	var password string

	// Check if we need to get a decryption password.
	// This is only required for local keys
	if info.GetType() != keys.TypeLedger {
		// Get the keybase decryption password
		prompt := "Enter password to decrypt key"
		if cfg.RootCfg.Quiet {
			prompt = "" // No prompt
		}

		password, err = io.GetPassword(
			prompt,
			cfg.RootCfg.InsecurePasswordStdin,
		)
		if err != nil {
			return fmt.Errorf("unable to get decryption key, %w", err)
		}
	}

	sig, _, err := kb.Sign(args[0], password, payload)
	if err != nil {
		return fmt.Errorf("unable to sign data, %w", err)
	}

	// A Ledger signs with the device plugged in, whichever key it holds.
	if !pub.VerifyBytes(payload, sig) {
		return fmt.Errorf("the signature is not by %s's key; for a Ledger, connect the device that holds it", args[0])
	}

	proof, err := json.MarshalIndent(std.NewSignDataProof(payload, pub, sig), "", "  ")
	if err != nil {
		return fmt.Errorf("unable to marshal proof to JSON, %w", err)
	}

	if cfg.OutputDocument == "" {
		io.Println(string(proof))
		return nil
	}

	// Whoever holds a proof can present it.
	if err := writePrivateFile(cfg.OutputDocument, string(proof)); err != nil {
		return fmt.Errorf("unable to write proof to %s, %w", cfg.OutputDocument, err)
	}

	io.Printf("\nProof generated and successfully saved to %s\n", cfg.OutputDocument)

	return nil
}

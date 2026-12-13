package local

import (
	"fmt"
	"os"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1mldsa65"
	"github.com/gnolang/gno/tm2/pkg/errors"
	osm "github.com/gnolang/gno/tm2/pkg/os"
)

// FileKey is a struct that contains the private key, public key, and address of a
// FileSigner. It is persisted to disk in JSON format using amino.
// NOTE: keep in sync with gno.land/cmd/gnoland/secrets.go
type FileKey struct {
	PrivKey crypto.PrivKey `json:"priv_key" comment:"the validator private key"`
	PubKey  crypto.PubKey  `json:"pub_key" comment:"the validator public key"`
	Address types.Address  `json:"address" comment:"the validator address"`
}

// FileKey validation errors.
var (
	errInvalidPrivateKey = errors.New("invalid private key")
	errPublicKeyMismatch = errors.New("public key does not match private key derivation")
	errAddressMismatch   = errors.New("address does not match public key")
)

// validate validates the FileKey.
func (fk *FileKey) validate() error {
	// Make sure the private key is set.
	if fk.PrivKey == nil {
		return errInvalidPrivateKey
	}

	// Make sure the public key is derived from the private one.
	if !fk.PrivKey.PubKey().Equals(fk.PubKey) {
		return errPublicKeyMismatch
	}

	// Make sure the address is derived from the public key.
	if fk.PubKey.Address().Compare(fk.Address) != 0 {
		return errAddressMismatch
	}

	return nil
}

// save persists the FileKey to its file path.
func (fk *FileKey) save(filePath string) error {
	// Check if the FileKey is valid.
	if err := fk.validate(); err != nil {
		return err
	}

	// Marshal the FileKey to JSON bytes using amino.
	jsonBytes, err := amino.MarshalJSONIndent(fk, "", "  ")
	if err != nil {
		return fmt.Errorf("unable to marshal FileKey to JSON: %w", err)
	}

	// Write the JSON bytes to the file.
	if err := osm.WriteFileAtomic(filePath, jsonBytes, 0o600); err != nil {
		return err
	}

	return nil
}

// LoadFileKey reads a FileKey from the given file path.
func LoadFileKey(filePath string) (*FileKey, error) {
	// Read the JSON bytes from the file.
	rawJSONBytes, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}

	// Unmarshal the JSON bytes into a FileKey using amino.
	fk := &FileKey{}
	err = amino.UnmarshalJSON(rawJSONBytes, fk)
	if err != nil {
		return nil, fmt.Errorf("unable to unmarshal FileKey from %v: %w", filePath, err)
	}

	// Validate the FileKey.
	if err := fk.validate(); err != nil {
		return nil, err
	}

	return fk, nil
}

// Supported validator key types.
const (
	KeyTypeEd25519 = "ed25519"
	// KeyTypeSecp256k1MLDSA65 is the composite post-quantum validator key: a
	// signature needs both a secp256k1 and an ML-DSA-65 signature to verify.
	// Standalone ML-DSA-65 is not offered for validators.
	KeyTypeSecp256k1MLDSA65 = "secp256k1-mldsa65"
	DefaultKeyType          = KeyTypeEd25519
)

// ErrUnknownKeyType is returned for an unsupported key type.
var ErrUnknownKeyType = errors.New("unknown key type")

// GenerateFileKey generates a new random ed25519 FileKey.
func GenerateFileKey() *FileKey {
	fk, _ := GenerateFileKeyOfType(DefaultKeyType)
	return fk
}

// GenerateFileKeyOfType generates a new random FileKey of the given type
// (KeyTypeEd25519 or KeyTypeSecp256k1MLDSA65). An empty type means the default.
func GenerateFileKeyOfType(keyType string) (*FileKey, error) {
	var privKey crypto.PrivKey

	switch keyType {
	case "", KeyTypeEd25519:
		privKey = ed25519.GenPrivKey()
	case KeyTypeSecp256k1MLDSA65:
		privKey = secp256k1mldsa65.GenPrivKey()
	default:
		return nil, fmt.Errorf("%w %q, expected %s or %s", ErrUnknownKeyType, keyType, KeyTypeEd25519, KeyTypeSecp256k1MLDSA65)
	}

	return &FileKey{
		PrivKey: privKey,
		PubKey:  privKey.PubKey(),
		Address: privKey.PubKey().Address(),
	}, nil
}

// GeneratePersistedFileKey generates a new random ed25519 FileKey persisted to disk.
func GeneratePersistedFileKey(filePath string) (*FileKey, error) {
	return GeneratePersistedFileKeyOfType(filePath, DefaultKeyType)
}

// GeneratePersistedFileKeyOfType generates a new random FileKey of the given
// type persisted to disk.
func GeneratePersistedFileKeyOfType(filePath, keyType string) (*FileKey, error) {
	fk, err := GenerateFileKeyOfType(keyType)
	if err != nil {
		return nil, err
	}

	if err := fk.save(filePath); err != nil {
		return nil, err
	}

	return fk, nil
}

// LoadOrMakeFileKey returns a new FileKey instance from the given file path.
// If the file does not exist, a new FileKey is generated and persisted to disk.
func LoadOrMakeFileKey(filePath string) (*FileKey, error) {
	// If the file exists, load the FileKey from the file.
	if osm.FileExists(filePath) {
		return LoadFileKey(filePath)
	}

	// If the file does not exist, generate a new FileKey and persist it to disk.
	return GeneratePersistedFileKey(filePath)
}

package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/bft/privval"
	signer "github.com/gnolang/gno/tm2/pkg/bft/privval/signer/local"
	fstate "github.com/gnolang/gno/tm2/pkg/bft/privval/state"
	bft "github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/commands"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1mldsa65"
	"github.com/gnolang/gno/tm2/pkg/p2p/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func verifyValidatorKey(t *testing.T, path string) {
	t.Helper()

	_, err := signer.LoadFileKey(path)
	require.NoError(t, err)
}

func verifyValidatorState(t *testing.T, path string) {
	t.Helper()

	validatorState, err := fstate.LoadFileState(path)
	require.NoError(t, err)

	assert.Zero(t, validatorState.Height)
	assert.Zero(t, validatorState.Round)
	assert.Zero(t, validatorState.Step)
	assert.Nil(t, validatorState.Signature)
	assert.Nil(t, validatorState.SignBytes)
}

func verifyNodeKey(t *testing.T, path string) {
	t.Helper()

	_, err := types.LoadNodeKey(path)
	require.NoError(t, err)
}

func TestSecrets_Init_All(t *testing.T) {
	t.Parallel()

	t.Run("invalid data directory", func(t *testing.T) {
		t.Parallel()

		// Create the command
		cmd := newRootCmd(commands.NewTestIO())
		args := []string{
			"secrets",
			"init",
			"--data-dir",
			"",
		}

		// Run the command
		cmdErr := cmd.ParseAndRun(context.Background(), args)
		assert.ErrorContains(t, cmdErr, errInvalidDataDir.Error())
	})

	t.Run("all secrets initialized", func(t *testing.T) {
		t.Parallel()

		// Create a temporary directory
		tempDir := t.TempDir()

		// Create the command
		cmd := newRootCmd(commands.NewTestIO())
		args := []string{
			"secrets",
			"init",
			"--data-dir",
			tempDir,
		}

		// Run the command
		cmdErr := cmd.ParseAndRun(context.Background(), args)
		require.NoError(t, cmdErr)

		// Verify the validator key is saved
		verifyValidatorKey(t, filepath.Join(tempDir, defaultValidatorKeyName))

		// Verify the last sign validator state is saved
		verifyValidatorState(t, filepath.Join(tempDir, defaultValidatorStateName))

		// Verify the node p2p key is saved
		verifyNodeKey(t, filepath.Join(tempDir, defaultNodeKeyName))
	})

	t.Run("no secrets overwritten", func(t *testing.T) {
		t.Parallel()

		// Create a temporary directory
		tempDir := t.TempDir()

		// Create the command
		cmd := newRootCmd(commands.NewTestIO())
		args := []string{
			"secrets",
			"init",
			"--data-dir",
			tempDir,
		}

		// Run the command
		cmdErr := cmd.ParseAndRun(context.Background(), args)
		require.NoError(t, cmdErr)

		// Verify the validator key is saved
		verifyValidatorKey(t, filepath.Join(tempDir, defaultValidatorKeyName))

		// Verify the last sign validator state is saved
		verifyValidatorState(t, filepath.Join(tempDir, defaultValidatorStateName))

		// Verify the node p2p key is saved
		verifyNodeKey(t, filepath.Join(tempDir, defaultNodeKeyName))

		// Attempt to reinitialize the secrets, without the overwrite permission
		cmdErr = cmd.ParseAndRun(context.Background(), args)
		require.ErrorIs(t, cmdErr, errOverwriteNotEnabled)
	})
}

func TestSecrets_Init_Single(t *testing.T) {
	t.Parallel()

	testTable := []struct {
		name         string
		keyValue     string
		expectedFile string
		verifyFn     func(*testing.T, string)
	}{
		{
			"validator key initialized",
			validatorPrivateKeyKey,
			defaultValidatorKeyName,
			verifyValidatorKey,
		},
		{
			"validator state initialized",
			validatorStateKey,
			defaultValidatorStateName,
			verifyValidatorState,
		},
		{
			"node p2p key initialized",
			nodeIDKey,
			defaultNodeKeyName,
			verifyNodeKey,
		},
	}

	for _, testCase := range testTable {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			var (
				tempDir = t.TempDir()

				expectedPath = filepath.Join(tempDir, testCase.expectedFile)
			)

			// Create the command
			cmd := newRootCmd(commands.NewTestIO())
			args := []string{
				"secrets",
				"init",
				"--data-dir",
				tempDir,
				testCase.keyValue,
			}

			// Run the command
			cmdErr := cmd.ParseAndRun(context.Background(), args)
			require.NoError(t, cmdErr)

			// Verify the validator key is saved
			testCase.verifyFn(t, expectedPath)
		})
	}
}

func TestSecrets_Init_Single_Overwrite(t *testing.T) {
	t.Parallel()

	testTable := []struct {
		name         string
		keyValue     string
		expectedFile string
	}{
		{
			"validator key not overwritten",
			validatorPrivateKeyKey,
			defaultValidatorKeyName,
		},
		{
			"validator state not overwritten",
			validatorStateKey,
			defaultValidatorStateName,
		},
		{
			"node p2p key not overwritten",
			nodeIDKey,
			defaultNodeKeyName,
		},
	}

	for _, testCase := range testTable {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			tempDir := t.TempDir()

			// Create the command
			cmd := newRootCmd(commands.NewTestIO())
			args := []string{
				"secrets",
				"init",
				"--data-dir",
				tempDir,
				testCase.keyValue,
			}

			// Run the command
			cmdErr := cmd.ParseAndRun(context.Background(), args)
			require.NoError(t, cmdErr)

			// Attempt to reinitialize the secret, without the overwrite permission
			cmdErr = cmd.ParseAndRun(context.Background(), args)
			require.ErrorIs(t, cmdErr, errOverwriteNotEnabled)
		})
	}
}

func TestSecrets_Init_KeyType(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		flags   []string
		privT   any
		wantErr string
	}{
		{"default pins ed25519", nil, ed25519.PrivKeyEd25519{}, ""},
		{"explicit ed25519", []string{"--key-type", "ed25519"}, ed25519.PrivKeyEd25519{}, ""},
		{"secp256k1-mldsa65", []string{"--key-type", "secp256k1-mldsa65"}, secp256k1mldsa65.PrivKeySecp256k1MLDSA65{}, ""},
		{"standalone mldsa65 refused", []string{"--key-type", "mldsa65"}, nil, "unknown key type"},
		{"unknown", []string{"--key-type", "rsa"}, nil, "unknown key type"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			args := append([]string{"secrets", "init", "--data-dir", dir}, tc.flags...)

			err := newRootCmd(commands.NewTestIO()).ParseAndRun(context.Background(), args)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)

			keyPath := filepath.Join(dir, defaultValidatorKeyName)
			statePath := filepath.Join(dir, defaultValidatorStateName)

			// Load
			fk, err := signer.LoadFileKey(keyPath)
			require.NoError(t, err)
			assert.IsType(t, tc.privT, fk.PrivKey)

			// Sign a vote through the privval, then reload (checks the state signature)
			ls, err := signer.LoadOrMakeLocalSigner(keyPath)
			require.NoError(t, err)
			pv, err := privval.NewPrivValidator(ls, statePath)
			require.NoError(t, err)

			vote := &bft.Vote{Type: bft.PrecommitType, Height: 1}
			require.NoError(t, pv.SignVote("chain", vote))
			assert.True(t, fk.PubKey.VerifyBytes(vote.SignBytes("chain"), vote.Signature))
			require.NoError(t, pv.Close())

			_, err = privval.NewPrivValidator(ls, statePath)
			require.NoError(t, err)

			// get and verify accept the key
			require.NoError(t, newRootCmd(commands.NewTestIO()).ParseAndRun(context.Background(),
				[]string{"secrets", "verify", "--data-dir", dir}))
			require.NoError(t, newRootCmd(commands.NewTestIO()).ParseAndRun(context.Background(),
				[]string{"secrets", "get", "--data-dir", dir, "validator_key"}))
		})
	}
}

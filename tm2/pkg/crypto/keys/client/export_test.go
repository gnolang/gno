package client

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/commands"
	"github.com/gnolang/gno/tm2/pkg/crypto/keys"
	"github.com/gnolang/gno/tm2/pkg/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestKeybase generates a new test key-base
// Returns the temporary key-base, and its path
func newTestKeybase(t *testing.T) (keys.Keybase, string) {
	t.Helper()

	// Generate a temporary key-base directory
	kbHome, kbCleanUp := testutils.NewTestCaseDir(t)

	t.Cleanup(func() {
		kbCleanUp()
	})

	kb, err := keys.NewKeyBaseFromDir(kbHome)
	if err != nil {
		t.Fatalf(
			"unable to create a key base in directory %s, %v",
			kbHome,
			err,
		)
	}

	return kb, kbHome
}

// addRandomKeyToKeybase adds a random key to the key-base
func addRandomKeyToKeybase(
	kb keys.Keybase,
	keyName,
	encryptPassword string,
) (keys.Info, error) {
	// Generate a random mnemonic
	mnemonic, err := GenerateMnemonic(mnemonicEntropySize)
	if err != nil {
		return nil, fmt.Errorf(
			"unable to generate a mnemonic phrase, %w",
			err,
		)
	}

	// Add the key to the key base
	return kb.CreateAccount(
		keyName,
		mnemonic,
		"",
		encryptPassword,
		0,
		0,
	)
}

type testCmdKeyOptsBase struct {
	kbHome  string
	keyName string
}

type testExportKeyOpts struct {
	testCmdKeyOptsBase

	outputPath string
}

// exportKey runs the private key export command
// using the provided options
func exportKey(
	exportOpts testExportKeyOpts,
	input io.Reader,
) error {
	cfg := &ExportCfg{
		RootCfg: &BaseCfg{
			BaseOptions: BaseOptions{
				Home:                  exportOpts.kbHome,
				InsecurePasswordStdin: true,
			},
		},
		NameOrBech32: exportOpts.keyName,
		OutputPath:   exportOpts.outputPath,
	}

	cmdIO := commands.NewTestIO()
	cmdIO.SetIn(input)

	return execExport(cfg, cmdIO)
}

// exportTestKey exports a fresh key, without an armor passphrase, to outputPath
func exportTestKey(t *testing.T, outputPath string) error {
	t.Helper()

	kb, kbHome := newTestKeybase(t)
	info, err := addRandomKeyToKeybase(kb, "key name", "password")
	require.NoError(t, err)

	return exportKey(testExportKeyOpts{
		testCmdKeyOptsBase: testCmdKeyOptsBase{
			kbHome:  kbHome,
			keyName: info.GetName(),
		},
		outputPath: outputPath,
	}, strings.NewReader("password\n\n"))
}

// TestExport_ExportKey makes sure the key can be exported correctly
func TestExport_ExportKey(t *testing.T) {
	t.Parallel()

	const (
		keyName  = "key name"
		password = "password"
	)

	testTable := []struct {
		name     string
		baseOpts testCmdKeyOptsBase
		input    io.Reader
	}{
		{
			"encrypted key export",
			testCmdKeyOptsBase{},
			strings.NewReader(
				fmt.Sprintf(
					"%s\n%s\n%s\n",
					password, // decrypt
					password, // encrypt
					password, // encrypt confirm
				),
			),
		},
		{
			"unencrypted key export",
			testCmdKeyOptsBase{},
			strings.NewReader(
				fmt.Sprintf(
					"%s\n\n",
					password, // decrypt
				),
			),
		},
	}

	for _, testCase := range testTable {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			// Generate a temporary key-base directory
			kb, kbHome := newTestKeybase(t)

			// Add an initial key to the key base
			info, err := addRandomKeyToKeybase(kb, keyName, password)
			require.NoError(t, err)

			outputFile, outputCleanupFn := testutils.NewTestFile(t)
			t.Cleanup(func() {
				outputCleanupFn()
			})

			// Make sure the command executes correctly
			require.NoError(
				t,
				exportKey(
					testExportKeyOpts{
						testCmdKeyOptsBase: testCmdKeyOptsBase{
							kbHome:  kbHome,
							keyName: info.GetName(),
						},
						outputPath: outputFile.Name(),
					},
					testCase.input,
				),
			)

			// Make sure the encrypted armor has been written to disk
			buff, err := os.ReadFile(outputFile.Name())
			require.NoError(t, err)

			assert.Contains(t, string(buff), "-----BEGIN TENDERMINT PRIVATE KEY-----")
			assert.Contains(t, string(buff), "-----END TENDERMINT PRIVATE KEY-----")
		})
	}
}

func TestExport_ExportKeyFileMode(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("file permission modes are not supported on Windows")
	}

	for _, name := range []string{"new", "existing", "symlink"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			outputPath := filepath.Join(t.TempDir(), "key.armor")
			targetPath := outputPath
			var (
				held *os.File
				err  error
			)
			if name != "new" {
				require.NoError(t, os.WriteFile(outputPath, nil, 0o644))
				require.NoError(t, os.Chmod(outputPath, 0o644))

				// A reader that opened the old file must not see the new armor
				held, err = os.Open(outputPath)
				require.NoError(t, err)
				t.Cleanup(func() { held.Close() })
			}
			if name == "symlink" {
				outputPath = filepath.Join(filepath.Dir(targetPath), "key-link.armor")
				require.NoError(t, os.Symlink(targetPath, outputPath))
			}

			require.NoError(t, exportTestKey(t, outputPath))

			if name == "symlink" {
				linkInfo, err := os.Lstat(outputPath)
				require.NoError(t, err)
				assert.NotZero(t, linkInfo.Mode()&os.ModeSymlink)
			}
			fileInfo, err := os.Stat(targetPath)
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o600), fileInfo.Mode().Perm())
			contents, err := os.ReadFile(targetPath)
			require.NoError(t, err)
			assert.Contains(t, string(contents), "-----BEGIN TENDERMINT PRIVATE KEY-----")
			assert.Contains(t, string(contents), "-----END TENDERMINT PRIVATE KEY-----")

			if held != nil {
				stale, err := io.ReadAll(held)
				require.NoError(t, err)
				assert.Empty(t, string(stale))
			}
		})
	}
}

func TestExport_RejectDanglingSymlink(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on Windows")
	}

	dir := t.TempDir()
	target := filepath.Join(dir, "missing.armor")
	link := filepath.Join(dir, "key-link.armor")
	require.NoError(t, os.Symlink(target, link))

	require.Error(t, exportTestKey(t, link))
	got, err := os.Readlink(link)
	require.NoError(t, err)
	assert.Equal(t, target, got)
	_, err = os.Stat(target)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestExport_ExportKeyWithEmptyName(t *testing.T) {
	t.Parallel()

	// Generate a temporary key-base directory
	_, kbHome := newTestKeybase(t)
	err := exportKey(
		testExportKeyOpts{
			testCmdKeyOptsBase: testCmdKeyOptsBase{
				kbHome:  kbHome,
				keyName: "",
			},
		},
		nil,
	)
	assert.EqualError(t, err, "key to be exported shouldn't be empty")
}

func TestExport_ExportKeyWithEmptyOutputPath(t *testing.T) {
	t.Parallel()

	_, kbHome := newTestKeybase(t)
	err := exportKey(
		testExportKeyOpts{
			testCmdKeyOptsBase: testCmdKeyOptsBase{
				kbHome:  kbHome,
				keyName: "key name",
			},
		},
		nil,
	)
	assert.EqualError(t, err, "output path shouldn't be empty")
}

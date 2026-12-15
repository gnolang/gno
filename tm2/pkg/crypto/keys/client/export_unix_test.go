//go:build unix

package client

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/commands"
	"github.com/gnolang/gno/tm2/pkg/crypto/keys/armor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExport_ExportKeyFIFO(t *testing.T) {
	t.Parallel()

	mkfifo := func(perm fs.FileMode) string {
		path := filepath.Join(t.TempDir(), "key.armor")
		require.NoError(t, syscall.Mkfifo(path, uint32(perm)))
		require.NoError(t, os.Chmod(path, perm))
		return path
	}

	// e.g. process substitution
	path := mkfifo(0o600)
	received := make(chan string, 1)
	go func() {
		b, _ := os.ReadFile(path)
		received <- string(b)
	}()
	require.NoError(t, exportTestKey(t, path))
	assert.Contains(t, <-received, "-----BEGIN TENDERMINT PRIVATE KEY-----")

	// Refused before the open, so no reader is needed
	assert.Error(t, exportTestKey(t, mkfifo(0o666)))
}

// TestExport_ExportKeyDescriptorPath stands in for `-output-path /dev/stdout`
// with stdout redirected to a file
func TestExport_ExportKeyDescriptorPath(t *testing.T) {
	t.Parallel()

	outputPath := filepath.Join(t.TempDir(), "key.armor")
	f, err := os.OpenFile(outputPath, os.O_WRONLY|os.O_CREATE, 0o644)
	require.NoError(t, err)
	defer f.Close()
	require.NoError(t, f.Chmod(0o644))
	require.NoError(t, os.WriteFile(outputPath, []byte(strings.Repeat("old contents\n", 64)), 0o644))
	before, err := f.Stat()
	require.NoError(t, err)

	require.NoError(t, exportTestKey(t, fmt.Sprintf("/dev/fd/%d", f.Fd())))

	after, err := os.Stat(outputPath)
	require.NoError(t, err)
	assert.True(t, os.SameFile(before, after))
	assert.Equal(t, os.FileMode(0o600), after.Mode().Perm())
	contents, err := os.ReadFile(outputPath)
	require.NoError(t, err)
	assert.Contains(t, string(contents), "-----BEGIN TENDERMINT PRIVATE KEY-----")
	assert.NotContains(t, string(contents), "old contents")
}

// TestExport_ExportKeyToRedirectedStdout stands in for
// `gnokey export -output-path /dev/stdout > k.armor`, where the command's own
// output goes to the same file as the armor
func TestExport_ExportKeyToRedirectedStdout(t *testing.T) {
	t.Parallel()

	// The shell creates the file with the umask's mode before gnokey runs
	for _, perm := range []fs.FileMode{0o644, 0o600} {
		t.Run(perm.String(), func(t *testing.T) {
			t.Parallel()

			kb, kbHome := newTestKeybase(t)
			info, err := addRandomKeyToKeybase(kb, "key name", "password")
			require.NoError(t, err)
			privKey, err := kb.ExportPrivKey(info.GetName(), "password")
			require.NoError(t, err)

			stdout, err := os.Create(filepath.Join(t.TempDir(), "k.armor"))
			require.NoError(t, err)
			defer stdout.Close()
			require.NoError(t, stdout.Chmod(perm))

			var stderr bytes.Buffer
			cmdIO := commands.NewTestIO()
			// An empty armor passphrase also prints a warning to stdout first
			cmdIO.SetIn(strings.NewReader("password\n\n"))
			cmdIO.SetOut(commands.WriteNopCloser(stdout))
			cmdIO.SetErr(commands.WriteNopCloser(&stderr))
			require.NoError(t, execExport(&ExportCfg{
				RootCfg: &BaseCfg{BaseOptions: BaseOptions{
					Home:                  kbHome,
					InsecurePasswordStdin: true,
				}},
				NameOrBech32: info.GetName(),
				OutputPath:   fmt.Sprintf("/dev/fd/%d", stdout.Fd()),
			}, cmdIO))

			contents, err := os.ReadFile(stdout.Name())
			require.NoError(t, err)
			got, err := armor.UnarmorDecryptPrivKey(string(contents), "")
			require.NoError(t, err, "%q", contents)
			assert.True(t, privKey.Equals(got))
			assert.Equal(t, perm == 0o644, strings.Contains(stderr.String(), "other users can read"), stderr.String())
		})
	}
}

func TestIsDescriptorPath(t *testing.T) {
	t.Parallel()

	for _, path := range []string{"/dev/stdout", "/dev/stderr", "/dev/fd/1", "/proc/self/fd/1"} {
		assert.True(t, isDescriptorPath(path), path)
	}
	for _, path := range []string{"/dev/shm/key.armor", "/proc/key.armor", "key.armor"} {
		assert.False(t, isDescriptorPath(path), path)
	}
}

type otherOwnerInfo struct {
	fs.FileInfo
	st syscall.Stat_t
}

func (i otherOwnerInfo) Sys() any { return &i.st }

// withOtherOwner stands in for a file, pipe or FIFO another user created
func withOtherOwner(fi fs.FileInfo) fs.FileInfo {
	other := otherOwnerInfo{FileInfo: fi, st: *fi.Sys().(*syscall.Stat_t)}
	other.st.Uid++
	return other
}

func TestCheckPrivateFIFO(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "pipe")
	require.NoError(t, syscall.Mkfifo(path, 0o600))
	for _, perm := range []fs.FileMode{0o600, 0o640, 0o660, 0o604, 0o666} {
		require.NoError(t, os.Chmod(path, perm))
		fi, err := os.Stat(path)
		require.NoError(t, err)
		if perm == 0o600 {
			assert.NoError(t, checkPrivateFIFO(path, fi))
		} else {
			assert.Error(t, checkPrivateFIFO(path, fi), "mode %o", perm)
		}
	}

	require.NoError(t, os.Chmod(path, 0o600))
	fi, err := os.Stat(path)
	require.NoError(t, err)
	assert.Error(t, checkPrivateFIFO(path, withOtherOwner(fi)))

	// A named FIFO reached through a descriptor path, as with stdout
	// redirected into a planted FIFO, is still checked
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	require.NoError(t, err)
	defer f.Close()
	fdPath := fmt.Sprintf("/dev/fd/%d", f.Fd())
	fi, err = os.Stat(fdPath)
	require.NoError(t, err)
	assert.Error(t, checkPrivateFIFO(fdPath, withOtherOwner(fi)))

	// Unlinking a named FIFO must not give it the anonymous-pipe exception.
	require.NoError(t, os.Chmod(path, 0o640))
	require.NoError(t, os.Remove(path))
	fi, err = f.Stat()
	require.NoError(t, err)
	assert.Error(t, checkPrivateFIFO(fdPath, fi))

	// An anonymous pipe on a descriptor path, as with
	// `sudo gnokey export ... | gpg`, is accepted from any owner
	r, w, err := os.Pipe()
	require.NoError(t, err)
	defer r.Close()
	defer w.Close()
	pipePath := fmt.Sprintf("/dev/fd/%d", w.Fd())
	fi, err = os.Stat(pipePath)
	require.NoError(t, err)
	assert.NoError(t, checkPrivateFIFO(pipePath, withOtherOwner(fi)))
}

func TestCanWriteInPlace(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "key.armor")
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	for _, perm := range []fs.FileMode{0o640, 0o604, 0o600} {
		require.NoError(t, os.Chmod(path, perm))
		fi, err := os.Stat(path)
		require.NoError(t, err)
		assert.Equal(t, perm == 0o600, canWriteInPlace(fi), "mode %o", perm)
	}

	// Only root may write a file another user owns, as for a file
	// bind-mounted into a container
	fi, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.Geteuid() == 0, canWriteInPlace(withOtherOwner(fi)))
}

// TestWritePrivateFile_ReadOnly covers existing files that cannot simply be
// replaced. A read-only directory also stands in for a bind-mounted file.
func TestWritePrivateFile_ReadOnly(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root bypasses file permissions")
	}

	for _, tc := range []struct {
		name              string
		filePerm, dirPerm fs.FileMode
		written           bool
	}{
		// os.WriteFile refused a file the user cannot write
		{"read-only file", 0o400, 0o700, false},
		// No other user can have opened it, so it is written in place
		{"owner-only file in read-only dir", 0o600, 0o555, true},
		{"readable file in read-only dir", 0o644, 0o555, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			outputPath := filepath.Join(dir, "key.armor")
			require.NoError(t, os.WriteFile(outputPath, []byte("old armor\n"), tc.filePerm))
			require.NoError(t, os.Chmod(outputPath, tc.filePerm))
			require.NoError(t, os.Chmod(dir, tc.dirPerm))
			t.Cleanup(func() { os.Chmod(dir, 0o700) })

			err := writePrivateFile(outputPath, "new armor\n")
			contents, readErr := os.ReadFile(outputPath)
			require.NoError(t, readErr)
			if tc.written {
				require.NoError(t, err)
				assert.Equal(t, "new armor\n", string(contents))
			} else {
				assert.ErrorIs(t, err, fs.ErrPermission)
				assert.Equal(t, "old armor\n", string(contents))
			}
		})
	}
}

// TestWritePrivateFile_SymlinkDotDot checks that the temp file is created where
// the kernel resolves link/.., not in the lexical parent, which for a link to
// another filesystem makes the rename fail with EXDEV
func TestWritePrivateFile_SymlinkDotDot(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root bypasses file permissions")
	}

	// A read-only lexical parent stands in for another filesystem
	lexical, target := t.TempDir(), t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(target, "sub"), 0o700))
	require.NoError(t, os.Symlink(filepath.Join(target, "sub"), filepath.Join(lexical, "link")))
	require.NoError(t, os.Chmod(lexical, 0o555))
	t.Cleanup(func() { os.Chmod(lexical, 0o700) })

	require.NoError(t, writePrivateFile(lexical+"/link/../key.armor", "armor\n"))
	contents, err := os.ReadFile(filepath.Join(target, "key.armor"))
	require.NoError(t, err)
	assert.Equal(t, "armor\n", string(contents))
}

// TestRewriteRegularFile_Rewinds stands in for darwin, where opening
// /dev/fd/N shares the offset of a descriptor that has already written output
func TestRewriteRegularFile_Rewinds(t *testing.T) {
	t.Parallel()

	f, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	require.NoError(t, err)
	defer f.Close()
	_, err = f.WriteString("WARNING: earlier output\n")
	require.NoError(t, err)

	require.NoError(t, rewriteRegularFile(f, "armor\n"))
	contents, err := os.ReadFile(f.Name())
	require.NoError(t, err)
	assert.Equal(t, "armor\n", string(contents))
}

func TestExport_ExportKeyAnonymousPipe(t *testing.T) {
	t.Parallel()

	r, w, err := os.Pipe()
	require.NoError(t, err)
	defer r.Close()
	defer w.Close()

	require.NoError(t, exportTestKey(t, fmt.Sprintf("/dev/fd/%d", w.Fd())))
	require.NoError(t, w.Close())
	contents, err := io.ReadAll(r)
	require.NoError(t, err)
	assert.Contains(t, string(contents), "-----BEGIN TENDERMINT PRIVATE KEY-----")
}

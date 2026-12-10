package client

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/gnolang/gno/tm2/pkg/commands"
	"github.com/gnolang/gno/tm2/pkg/crypto/keys"
	"github.com/gnolang/gno/tm2/pkg/crypto/keys/armor"
	osm "github.com/gnolang/gno/tm2/pkg/os"
)

type ExportCfg struct {
	RootCfg *BaseCfg

	NameOrBech32 string
	OutputPath   string
}

func NewExportCmd(rootCfg *BaseCfg, io commands.IO) *commands.Command {
	cfg := &ExportCfg{
		RootCfg: rootCfg,
	}

	return commands.NewCommand(
		commands.Metadata{
			Name:       "export",
			ShortUsage: "export [flags]",
			ShortHelp:  "exports private key armor",
		},
		cfg,
		func(_ context.Context, args []string) error {
			return execExport(cfg, io)
		},
	)
}

func (c *ExportCfg) RegisterFlags(fs *flag.FlagSet) {
	fs.StringVar(
		&c.NameOrBech32,
		"key",
		"",
		"name or bech32 address of the private key",
	)

	fs.StringVar(
		&c.OutputPath,
		"output-path",
		"",
		"the desired output path for the armor file",
	)
}

func execExport(cfg *ExportCfg, io commands.IO) error {
	// check keyname
	if cfg.NameOrBech32 == "" {
		return errors.New("key to be exported shouldn't be empty")
	}
	if cfg.OutputPath == "" {
		return errors.New("output path shouldn't be empty")
	}
	// A file the shell created for -output-path /dev/stdout > k.armor gets the
	// umask's mode, so other users may open it before the armor makes it 0600
	if isDescriptorPath(cfg.OutputPath) {
		if fi, err := os.Stat(cfg.OutputPath); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o044 != 0 {
			io.ErrPrintfln("WARNING: other users can read the file behind %s, and one who opens it before the armor is written can read the armor. Consider passing the file name to -output-path, or setting the umask to 077 and trying again.", cfg.OutputPath)
		}
	}

	// Create a new instance of the key-base
	kb, err := keys.NewKeyBaseFromDir(cfg.RootCfg.Home)
	if err != nil {
		return fmt.Errorf(
			"unable to create a key base from directory %s, %w",
			cfg.RootCfg.Home,
			err,
		)
	}

	// Get the key-base decrypt password
	decryptPassword, err := io.GetPassword(
		"Enter a passphrase to decrypt your private key from disk:",
		cfg.RootCfg.InsecurePasswordStdin,
	)
	if err != nil {
		return fmt.Errorf(
			"unable to retrieve decrypt password from user, %w",
			err,
		)
	}

	var keyArmor string

	// Export the private key from the keybase
	privateKey, err := kb.ExportPrivKey(cfg.NameOrBech32, decryptPassword)
	if err != nil {
		return fmt.Errorf("unable to export private key, %w", err)
	}

	// Get the armor encrypt password
	pw, err := promptPassphrase(io, cfg.RootCfg.InsecurePasswordStdin)
	if err != nil {
		return err
	}

	keyArmor = armor.EncryptArmorPrivKey(privateKey, pw)

	// Write the armor to disk
	if err := writePrivateFile(cfg.OutputPath, keyArmor); err != nil {
		return fmt.Errorf(
			"unable to write encrypted armor to file, %w",
			err,
		)
	}

	// A descriptor path already carries the armor, and with stdout redirected
	// to a file, Linux would write this message over the start of the armor
	if !isDescriptorPath(cfg.OutputPath) {
		io.Printfln("Key armor successfully saved to %s", cfg.OutputPath)
	}

	return nil
}

// writePrivateFile atomically replaces new and regular files with mode 0600 to
// prevent access through existing descriptors. Descriptor paths and non-regular
// files are written in place, as is a regular file that cannot be replaced
// when no other user can read it.
func writePrivateFile(path, data string) error {
	before, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("output path %q is a dangling symlink", path)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		// Create the temp file in the directory the kernel resolves, which for
		// link/../key.armor is not the one filepath.Dir names
		dir, file := filepath.Split(path)
		if dir, err = filepath.EvalSymlinks(dir + "."); err != nil {
			return err
		}
		return osm.WriteFileAtomic(filepath.Join(dir, file), []byte(data), 0o600)
	case err != nil:
		return err
	case isDescriptorPath(path) || !before.Mode().IsRegular():
		return writeInPlace(path, before, data)
	default:
		target, err := filepath.EvalSymlinks(path)
		if err != nil {
			return err
		}
		// Refuse a file the user cannot write, as os.WriteFile did
		f, err := os.OpenFile(target, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		f.Close()
		err = osm.WriteFileAtomic(target, []byte(data), 0o600)
		if !errors.Is(err, fs.ErrPermission) && !errors.Is(err, syscall.EBUSY) && !errors.Is(err, syscall.EROFS) {
			return err
		}
		// A read-only directory, or one on a read-only filesystem as under
		// docker run --read-only, cannot hold the temp file, and a bind-mounted
		// file cannot be renamed over.
		// Writing in place is only safe when no other user can read the file,
		// since a reader that opened it earlier would see the new contents.
		if !canWriteInPlace(before) {
			return fmt.Errorf("%w; not writing in place to %s, which another user owns or can read; export to a directory you can write instead, since chmod does not detach earlier readers", err, target)
		}
		return writeExistingInPlace(target, before, data)
	}
}

// writeExistingInPlace rewrites the regular file before describes, unless the
// path was swapped for another file.
func writeExistingInPlace(path string, before fs.FileInfo, data string) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()

	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(before, fi) {
		return errors.New("output path was replaced")
	}
	return rewriteRegularFile(f, data)
}

// isDescriptorPath reports whether path literally names an open descriptor.
// A symlink pointing at one of these names is not detected.
func isDescriptorPath(path string) bool {
	path = filepath.Clean(path)
	switch path {
	case "/dev/stdin", "/dev/stdout", "/dev/stderr":
		return true
	}
	return strings.HasPrefix(path, "/dev/fd/") || strings.HasPrefix(path, "/proc/self/fd/")
}

func writeInPlace(path string, fi fs.FileInfo, data string) (err error) {
	// Opening a FIFO blocks until a reader appears, so refuse it first
	if err := checkPrivateFIFO(path, fi); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()

	// Recheck in case the path was swapped. os.SameFile cannot be used
	// because macOS reports a different device for /dev/fd/N.
	if fi, err = f.Stat(); err != nil {
		return err
	}
	if err := checkPrivateFIFO(path, fi); err != nil {
		return err
	}
	if fi.Mode().IsRegular() {
		if !isDescriptorPath(path) {
			return errors.New("output path was replaced by a regular file")
		}
		return rewriteRegularFile(f, data)
	}

	_, err = f.WriteString(data)
	return err
}

// rewriteRegularFile makes an open regular file owner-only and replaces its
// contents.
func rewriteRegularFile(f *os.File, data string) error {
	if err := f.Chmod(0o600); err != nil {
		return err
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	// On darwin, opening /dev/fd/N shares the offset of descriptor N, which
	// may already be past earlier output
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err := f.WriteString(data)
	return err
}

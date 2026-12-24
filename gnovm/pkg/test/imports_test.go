package test

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	gno "github.com/gnolang/gno/gnovm/pkg/gnolang"
)

// A stdlib's gnomod.toml decides its gno version in tests, as on chain: one
// marked 0.10 parses its mut words and is checked as 0.10.
func TestLoadStdlibReadsGnomod(t *testing.T) {
	root := t.TempDir()
	write := func(pkg, mod, body string) {
		dir := filepath.Join(root, "gnovm", "stdlibs", pkg)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if mod != "" {
			gm := "module = \"" + pkg + "\"\ngno = \"" + mod + "\"\n"
			if err := os.WriteFile(filepath.Join(dir, "gnomod.toml"), []byte(gm), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, pkg+".gno"), []byte("package "+pkg+"\n"+body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("v10lib", "0.10", "func Set(b mut []byte) { b[0] = 1 }\n")
	write("v9lib", "0.9", "func Get(b []byte) byte { return b[0] }\n")
	write("nomodlib", "", "func Get(b []byte) byte { return b[0] }\n")
	for _, testing := range []bool{false, true} {
		for _, preprocessOnly := range []bool{false, true} {
			_, st := StoreWithOptions(root, io.Discard, StoreOptions{Testing: testing, PreprocessOnly: preprocessOnly})
			for pkg, want := range map[string]bool{"v10lib": true, "v9lib": false, "nomodlib": false} {
				pv := st.GetPackage(pkg, false)
				if pv == nil {
					t.Fatalf("testing=%v preprocessOnly=%v: %s not loaded", testing, preprocessOnly, pkg)
				}
				got := pv.GetPackageNode(st).GetAttribute(gno.ATTR_INTERREALM_V3) == true
				if got != want {
					t.Errorf("testing=%v preprocessOnly=%v: %s checked as 0.10 = %v, want %v", testing, preprocessOnly, pkg, got, want)
				}
			}
		}
	}
}

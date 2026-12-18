package gnolang_test

// TestV3ModelMatrix runs every write-matrix scenario on the VM (warm store)
// and on the model (interrealm_v3model_test.go), and fails on disagreement.
//
//	GNO_MATRIX=1 go test ./gnovm/pkg/gnolang -run TestV3ModelMatrix -count=1
//
// GNO_MATRIX_ID=<id regexp> narrows the run.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// v3Known are disagreements judged against the ADR; each is logged, not failed.
var v3Known = map[string]string{
	// vic (0.9) calls lib's 0.10 M(o mut *Obj) through vic's own unmarked
	// interface; the write to vic's gObj lands. D2.6 says such a call "runs
	// read-only (mutErasedCall), however the value was reached", but the VM
	// checks only calls made by 0.10 code (CallExpr.valueFT). Only the
	// caller's own data is written, as 0.9's R2c allows: doc unclear.
	"iface_vic.lib.byatk.a.vic09lib10": "doc unclear (D2.6 vs D2.1b)",
	"iface_vic.lib.byvic.a.vic09lib10": "doc unclear (D2.6 vs D2.1b)",
}

func v3FactsOf(s *mxScen) v3Facts {
	return v3Facts{
		form: s.form, kind: s.f.kind, actor: s.actor, setup: s.setup, target: s.target, sig: s.sig, own: s.f.own,
		ver: map[string]string{"lib": s.lib.ver, "far": s.far.ver, "vic": s.vic.ver, "atk": s.atk.ver},
	}
}

// v3Compare returns "" when the model and the VM agree, else how they differ.
func v3Compare(s *mxScen, v v3Verdict, r mxRun) string {
	vmDeploy := ""
	if strings.HasPrefix(r.deploy, "refused[") {
		vmDeploy = r.deploy[len("refused["):strings.IndexByte(r.deploy, ']')]
	}
	if v.deploy != vmDeploy {
		return fmt.Sprintf("deploy: model %q vm %q", v.deploy, r.deploy)
	}
	if vmDeploy != "" {
		return ""
	}
	vmRun := strings.HasPrefix(r.run, "panic")
	if v.run != vmRun {
		return fmt.Sprintf("run: model refused=%v (%s) vm %q", v.run, v.mode, r.run)
	}
	if s.read != "" && !vmRun && r.readBefore != "" {
		changed := r.readAfter != r.readBefore
		if want := v.changesVic(s.target); want != changed {
			return fmt.Sprintf("vic changed: model %v (%s) vm %v (%s -> %s)", want, v.mode, changed, r.readBefore, r.readAfter)
		}
	}
	return ""
}

func TestV3ModelMatrix(t *testing.T) {
	if os.Getenv("GNO_MATRIX") == "" {
		t.Skip("set GNO_MATRIX=1 to compare the 0.10 model with the VM on the write matrix")
	}
	var filter *regexp.Regexp
	if f := os.Getenv("GNO_MATRIX_ID"); f != "" {
		filter = regexp.MustCompile(f)
	}
	rootDir, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	n, known, bad := 0, 0, map[string]int{}
	for _, s := range mxGenerate() {
		if filter != nil && !filter.MatchString(s.id) {
			continue
		}
		n++
		f := v3FactsOf(s)
		v := v3Model(f)
		r := mxExec(rootDir, s, false)
		d := v3Compare(s, v, r)
		if why, ok := v3Known[s.id]; ok {
			if d == "" {
				t.Errorf("%s: listed as known (%s) but now agrees: drop it from v3Known", s.id, why)
			} else {
				known++
				t.Logf("known %s: %s: %s", s.id, why, d)
			}
			continue
		}
		if d != "" {
			bad[s.vers]++
			t.Errorf("%s: %s\n\tmodel rule: %s", s.id, d, v.rule)
		}
	}
	t.Logf("scenarios=%d known=%d new disagreements by versions=%v", n, known, bad)
}

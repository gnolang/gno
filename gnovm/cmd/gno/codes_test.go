package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Each refusal as the VM prints it, with its expected code. A new interrealm
// refusal should get a line here and, usually, a code.
var refusalSamples = map[string]string{
	"crossing function literal (realm first argument) declared in non-realm package: x":                    "GNO2001",
	"crossing function (realm first argument) declared in non-realm package: x":                            "GNO2001",
	".origin can only be used as the first argument to a crossing function":                                "GNO2002",
	"cross takes exactly one argument: the in-scope realm":                                                 "GNO2003",
	"cross argument must be a bare realm-typed identifier (a name, not an expression)":                     "GNO2004",
	"cross(rlm) can only be used as the first argument to a crossing-function call":                        "GNO2005",
	"crossing() is reserved and deprecated":                                                                "GNO2006",
	"missing realm argument in calling crossing function call f(1) (expected cur or cross(rlm))":           "GNO2007",
	"not enough arguments in call to beta.Set\n\thave (number)\n\twant (beta.realm, int)":                  "GNO2007",
	"only `cur` or `cross(rlm)` allowed as first arg to a crossing function; got call to f":                "GNO2008",
	"only `cur` or `cross(rlm)` are allowed as the first argument to a crossing function but got x":        "GNO2008",
	"cannot cur-call to external realm function gno.land/r/b.Set from gno.land/r/a":                        "GNO2009",
	"only the `cur` argument of a containing crossing function maybe passed by cross-call":                 "GNO2010",
	"crossing call `cross(rlm)` cannot be deferred directly — the deferred-call dispatch path":             "GNO2011",
	"cannot take the address of a realm-typed `cur`: the binding is fixed":                                 "GNO2012",
	"a crossing function's first realm argument must have name `cur`":                                      "GNO2013",
	"only the first realm type argument of a crossing function may have name `cur`":                        "GNO2014",
	"cannot reassign the crossing `cur` parameter: it names the realm":                                     "GNO2015",
	"cannot assign to a realm-typed `cur` in a range clause: it names the realm":                           "GNO2015",
	"`cur` is a contextual keyword: it may only be declared as the first parameter of a crossing function": "GNO2016",
	"cannot persist realm value: realm values are ephemeral and tied to a call frame":                      "GNO2017",
	"cannot append to readonly tainted slice":                                                              "GNO2018",
	"cannot copy to readonly tainted slice":                                                                "GNO2018",
	"cannot delete from readonly tainted map":                                                              "GNO2018",
	"cannot directly modify readonly tainted object (use a method or crossing function): x":                "GNO2018",
	"illegal conversion of readonly or externally stored value":                                            "GNO2019",
	"illegal conversion to external realm type":                                                            "GNO2019",
	"cross: rlm is not the current cur (stale capture or sibling frame)":                                   "GNO2020",
	"Sub: no live crossing frame":                                                                          "GNO2020",
	"crossing function f was entered without cross(), so it takes its caller's identity":                   "GNO2020",
	"cannot cross-call a non-crossing function gno.land/r/b.Get from gno.land/r/a":                         "GNO2021",
	"non-crossing function in cross call":                                                                  "GNO2021",
	"expected crossing function in a realm package":                                                        "GNO2021",
	"cannot persist object from the private realm gno.land/r/p":                                            "GNO2022",
	"cannot persist function or method from the private realm gno.land/r/p":                                "GNO2022",
	"cannot persist bound method from the private realm gno.land/r/p":                                      "GNO2022",
	"cannot persist package from the private realm gno.land/r/p":                                           "GNO2022",
	"cannot persist object of type defined in the private realm gno.land/r/p":                              "GNO2022",
	// Realm argument present, a later one missing: not GNO2007.
	"not enough arguments in call to beta.Set\n\thave (realm)\n\twant (beta.realm, int)":      "",
	"not enough arguments in call to beta.Set\n\thave (beta.realm)\n\twant (beta.realm, int)": "",
	`"strings" imported and not used`: "GNO1001",
	"undefined: foo":                  "",
}

func TestClassifyMsg(t *testing.T) {
	seen := map[string]bool{}
	for msg, want := range refusalSamples {
		got := ""
		if ci := classifyMsg(msg); ci != nil {
			got = ci.Code
		}
		assert.Equal(t, want, got, "message %q", msg)
		seen[got] = true
	}
	for _, ci := range codeTable {
		assert.True(t, seen[ci.Code], "code %s has no sample", ci.Code)
	}
}

func TestCodeTable(t *testing.T) {
	for _, ci := range codeTable {
		assert.Regexp(t, `^GNO\d{4}$`, ci.Code)
		for name, v := range map[string]string{"Title": ci.Title, "Text": ci.Text, "Wrong": ci.Wrong, "Right": ci.Right, "Help": ci.Help} {
			assert.NotEmpty(t, v, "%s: empty %s", ci.Code, name)
		}
	}
}

// TestCodeLiteralsInVM keeps the table in step with the VM: each code's
// Literal must still appear in the gnolang sources that panic with it.
func TestCodeLiteralsInVM(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "pkg", "gnolang", "*.go"))
	require.NoError(t, err)
	var src strings.Builder
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		require.NoError(t, err)
		src.Write(b)
	}
	all := src.String()
	for _, ci := range codeTable {
		if ci.Literal == "" {
			continue // message comes from go/types, not the VM
		}
		assert.Contains(t, all, ci.Literal, "%s: refusal text not found in gnovm/pkg/gnolang", ci.Code)
	}
}

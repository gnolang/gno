package params

import (
	"strconv"
	"strings"
	"testing"

	"gno.land/p/nt/uassert/v0"
)

// These tests cover proposal CONSTRUCTION. Reading a value back is possible --
// sys/params exposes typed getters (GetSysParamStrings and friends), which
// valset.gno and delegate_test.gno both use, and tests can seed with
// testing.SetSysParam* -- so add read-back assertions rather than assuming they
// cannot be written. End-to-end execution is additionally covered by the
// propX_filetest.gno files under r/gov/dao/.

func TestNewStringPropRequest(cur realm, t *testing.T) {
	pr := NewSysParamStringPropRequest(cur, "foo", "bar", "baz", "qux")
	if pr.Title() == "" {
		t.Errorf("executor shouldn't be nil")
	}
}

func TestNewSetHaltRequest(cur realm, t *testing.T) {
	pr := NewSetHaltRequest(cur, 100_000, "chain/gnoland1.1")
	if pr.Title() == "" {
		t.Errorf("proposal title shouldn't be empty")
	}
}

func TestNewSetHaltRequestNoVersion(cur realm, t *testing.T) {
	pr := NewSetHaltRequest(cur, 100_000, "")
	if pr.Title() == "" {
		t.Errorf("proposal title shouldn't be empty")
	}
}

func TestNewSetHaltRequestCancel(cur realm, t *testing.T) {
	pr := NewSetHaltRequest(cur, 0, "")
	if pr.Title() == "" {
		t.Errorf("proposal title shouldn't be empty")
	}
}

const (
	testHaltDigest = "sha256:abababababababababababababababababababababababababababababababab"
	testHaltImage  = "v1.9.0@" + testHaltDigest
	testHaltBinary = "linux/amd64=v1.9.0@" + testHaltDigest
)

func TestNewSetHaltWithArtifactsRequest(cur realm, t *testing.T) {
	pr := NewSetHaltWithArtifactsRequest(cur, 100_000, "v1.9.0", testHaltImage, []string{testHaltBinary})
	uassert.Equal(t, "Set node halt height and release artifacts", pr.Title())
	uassert.True(t, strings.Contains(pr.Description(), testHaltImage), "description names the image")
	uassert.True(t, strings.Contains(pr.Description(), testHaltBinary), "description names the binary")

	// Image only and binaries only are both accepted.
	NewSetHaltWithArtifactsRequest(cur, 100_000, "v1.9.0", testHaltImage, nil)
	NewSetHaltWithArtifactsRequest(cur, 100_000, "v1.9.0", "", []string{testHaltBinary})
}

func TestNewSetHaltWithArtifactsRequestCancel(cur realm, t *testing.T) {
	pr := NewSetHaltWithArtifactsRequest(cur, 0, "", "", nil)
	uassert.True(t, strings.Contains(pr.Description(), "Cancel"), "cancel description")
}

func TestNewSetHaltWithArtifactsRequestRefuses(cur realm, t *testing.T) {
	const (
		cancelMsg  = "a cancel (height 0) takes no version, image or binaries"
		versionMsg = "minVersion must be a release tag vMAJOR.MINOR.PATCH[-PRERELEASE] of at most 64 bytes"
		imageMsg   = "image must be v1.9.0@sha256:<64 lowercase hex>"
		binaryMsg  = "binary linux/amd64 must be v1.9.0@sha256:<64 lowercase hex>"
		platMsg    = "each binary must be <os>/<arch>=..., each part 1 to 16 lowercase letters and digits"
	)
	hex := testHaltDigest[len("sha256:"):]
	refuse := func(msg string, height int64, minVersion, image string, binaries []string) {
		uassert.PanicsWithMessage(t, cur, msg, func() {
			NewSetHaltWithArtifactsRequest(cur, height, minVersion, image, binaries)
		})
	}

	refuse("height must be non-negative", -1, "v1.9.0", testHaltImage, nil)
	refuse(cancelMsg, 0, "", testHaltImage, nil)
	refuse(cancelMsg, 0, "v1.9.0", "", nil)
	refuse(cancelMsg, 0, "", "", []string{testHaltBinary})
	refuse("artifacts need a minVersion to belong to", 100_000, "", testHaltImage, nil)
	refuse("no artifacts given: use NewSetHaltRequest", 100_000, "v1.9.0", "", nil)

	// minVersion: the node's rules for an artifact's version.
	for _, v := range []string{
		"1.9.0", "v1.9", "v1.9.0.1", "v01.9.0", "v1.9.0+meta", "v1.9.0-", "v1.9.0-rc..1",
		"v1.9.0-rc.01", "v1.9.0-rc_1", "chain/gnoland1.1", "chain/mainnet",
		"v1.9.0-" + strings.Repeat("a", 58), // 65 bytes
	} {
		refuse(versionMsg, 100_000, v, v+"@"+testHaltDigest, nil)
	}

	// image: the version, then a lowercase sha256.
	for _, img := range []string{
		"v1.8.0@" + testHaltDigest,
		"v1.9.0-rc.1@" + testHaltDigest, // a version that extends minVersion
		"v1.9.0@sha256:" + hex[:63],
		"v1.9.0@sha256:" + hex + "a",
		"v1.9.0@sha256:" + strings.ToUpper(hex),
		"v1.9.0@sha512:" + hex,
		"v1.9.0@sha256:" + hex[:62] + "\n#",
		"v1.9.0",
	} {
		refuse(imageMsg, 100_000, "v1.9.0", img, nil)
	}

	// binaries: platform, uniqueness, count, then the same rules as image.
	refuse(binaryMsg, 100_000, "v1.9.0", "", []string{"linux/amd64=v1.8.0@" + testHaltDigest})
	refuse(binaryMsg, 100_000, "v1.9.0", "", []string{"linux/amd64=v1.9.0@sha256:" + strings.ToUpper(hex)})
	for _, b := range []string{
		"v1.9.0@" + testHaltDigest,
		"linux=v1.9.0@" + testHaltDigest,
		"Linux/amd64=v1.9.0@" + testHaltDigest,
		"linux/arm/v7=v1.9.0@" + testHaltDigest,
		"linux\n# x/amd64=v1.9.0@" + testHaltDigest,
		strings.Repeat("a", 17) + "/amd64=v1.9.0@" + testHaltDigest,
	} {
		refuse(platMsg, 100_000, "v1.9.0", "", []string{b})
	}
	refuse("platform linux/amd64 listed twice", 100_000, "v1.9.0", "", []string{testHaltBinary, testHaltBinary})
	many := make([]string, 17)
	for i := range many {
		many[i] = "linux/a" + strconv.Itoa(i) + "=v1.9.0@" + testHaltDigest
	}
	refuse("at most 16 binaries", 100_000, "v1.9.0", "", many)
}

// The realm accepts a value exactly when the node does, on every case of the
// node's own tests (halt_cases_test.gno, generated from them). The realm
// accepts an artifact only for the minVersion it names, so the value is tried
// with that version, and with v1.9.0 so that a value naming no usable version
// still reaches the realm's checks of its platform and digest.
func TestNewSetHaltWithArtifactsRequestAgreesWithNode(cur realm, t *testing.T) {
	for _, tc := range haltArtifactCases {
		ref := tc.image
		if len(tc.binaries) > 0 {
			_, ref, _ = strings.Cut(tc.binaries[0], "=")
		}
		named, _, _ := strings.Cut(ref, "@")
		accepted := false
		for _, minVersion := range []string{named, "v1.9.0"} {
			if !panics(func() {
				NewSetHaltWithArtifactsRequest(cur, 100_000, minVersion, tc.image, tc.binaries)
			}) {
				accepted = true
			}
		}
		if accepted != tc.valid {
			t.Errorf("%s: realm accepts %t, node accepts %t", tc.name, accepted, tc.valid)
		}
	}
}

func panics(f func()) (did bool) {
	defer func() {
		if recover() != nil {
			did = true
		}
	}()
	f()
	return false
}

// The longest values the node accepts are accepted here too.
func TestNewSetHaltWithArtifactsRequestBounds(cur realm, t *testing.T) {
	v := "v1.9.0-" + strings.Repeat("a", 57) // 64 bytes
	bins := make([]string, 16)
	for i := range bins {
		bins[i] = strings.Repeat("a", 14) + strconv.Itoa(10+i) + "/" + strings.Repeat("b", 16) + "=" + v + "@" + testHaltDigest
	}
	NewSetHaltWithArtifactsRequest(cur, 100_000, v, v+"@"+testHaltDigest, bins)
	NewSetHaltWithArtifactsRequest(cur, 100_000, "v1.9.0-rc.1", "v1.9.0-rc.1@"+testHaltDigest, nil)
	NewSetHaltWithArtifactsRequest(cur, 100_000, "v0.0.0-0.a-b", "v0.0.0-0.a-b@"+testHaltDigest, nil)
}

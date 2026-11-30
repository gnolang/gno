package params

import (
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
	uassert.PanicsWithMessage(t, cur, "a cancel (height 0) takes no version, image or binaries", func() {
		NewSetHaltWithArtifactsRequest(cur, 0, "", testHaltImage, nil)
	})
	uassert.PanicsWithMessage(t, cur, "a cancel (height 0) takes no version, image or binaries", func() {
		NewSetHaltWithArtifactsRequest(cur, 0, "v1.9.0", "", nil)
	})
	uassert.PanicsWithMessage(t, cur, "artifacts need a minVersion to belong to", func() {
		NewSetHaltWithArtifactsRequest(cur, 100_000, "", testHaltImage, nil)
	})
	uassert.PanicsWithMessage(t, cur, "no artifacts given: use NewSetHaltRequest", func() {
		NewSetHaltWithArtifactsRequest(cur, 100_000, "v1.9.0", "", nil)
	})
	uassert.PanicsWithMessage(t, cur, "image v1.8.0@"+testHaltDigest+" does not name version v1.9.0", func() {
		NewSetHaltWithArtifactsRequest(cur, 100_000, "v1.9.0", "v1.8.0@"+testHaltDigest, nil)
	})
	// A prefix of the version is not the version.
	uassert.PanicsWithMessage(t, cur, "image v1.9.0-rc.1@"+testHaltDigest+" does not name version v1.9.0", func() {
		NewSetHaltWithArtifactsRequest(cur, 100_000, "v1.9.0", "v1.9.0-rc.1@"+testHaltDigest, nil)
	})
	uassert.PanicsWithMessage(t, cur, "binary linux/amd64=v1.8.0@"+testHaltDigest+" does not name version v1.9.0", func() {
		NewSetHaltWithArtifactsRequest(cur, 100_000, "v1.9.0", testHaltImage, []string{"linux/amd64=v1.8.0@" + testHaltDigest})
	})
	uassert.PanicsWithMessage(t, cur, "binary v1.9.0@"+testHaltDigest+" does not name version v1.9.0", func() {
		NewSetHaltWithArtifactsRequest(cur, 100_000, "v1.9.0", testHaltImage, []string{"v1.9.0@" + testHaltDigest})
	})
}

package rpcserver

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestClipForLog(t *testing.T) {
	t.Parallel()

	assert.Equal(t, strings.Repeat("a", 128)+"...(129 bytes)", ClipForLog(strings.Repeat("a", 129)), "cut to 128 bytes, marked")
	assert.Equal(t, strings.Repeat("a", 128), ClipForLog(strings.Repeat("a", 128)), "128 bytes kept whole")
	assert.Equal(t, strings.Repeat("b", 128)+"...(200 bytes)", ClipForLog([]byte(strings.Repeat("b", 200))), "a byte slice")
	assert.Equal(t, " !~", ClipForLog(" !~"), "printable ASCII kept, both ends")
	arg := []byte{0x01, '"'}
	ClipForLog(arg)
	assert.Equal(t, []byte{0x01, '"'}, arg, "the caller's bytes left as they were")
	assert.Equal(t, "??????", ClipForLog("\x1f\x7f\x80\xc3\"\\"), "control, DEL, high bytes, quote and backslash replaced")
}

package amino_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"runtime"
	"testing"
	"testing/iotest"
	"time"

	amino "github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMarshal(t *testing.T) {
	t.Parallel()

	cdc := amino.NewCodec()

	type SimpleStruct struct {
		String string
		Bytes  []byte
		Time   time.Time
	}

	s := SimpleStruct{
		String: "hello",
		Bytes:  []byte("goodbye"),
		Time:   time.Now().UTC().Truncate(time.Millisecond), // strip monotonic and timezone.
	}

	b, err := cdc.MarshalSized(s)
	assert.Nil(t, err)
	t.Logf("MarshalSized(s) -> %X", b)

	var s2 SimpleStruct
	err = cdc.UnmarshalSized(b, &s2)
	assert.Nil(t, err)
	assert.Equal(t, s, s2)
}

func TestUnmarshalReader(t *testing.T) {
	t.Parallel()

	cdc := amino.NewCodec()

	type SimpleStruct struct {
		String string
		Bytes  []byte
		Time   time.Time
	}

	s := SimpleStruct{
		String: "hello",
		Bytes:  []byte("goodbye"),
		Time:   time.Now().UTC().Truncate(time.Millisecond), // strip monotonic and timezone.
	}

	b, err := cdc.MarshalSized(s)
	assert.Nil(t, err)
	t.Logf("MarshalSized(s) -> %X", b)

	var s2 SimpleStruct
	_, err = cdc.UnmarshalSizedReader(bytes.NewBuffer(b), &s2, 0)
	assert.Nil(t, err)

	assert.Equal(t, s, s2)
}

type stringWrapper struct {
	S string
}

func TestUnmarshalReaderSize(t *testing.T) {
	t.Parallel()

	cdc := amino.NewCodec()

	s1 := stringWrapper{"foo"}
	b, err := cdc.MarshalSized(s1)
	assert.Nil(t, err)
	t.Logf("MarshalSized(s) -> %X", b)

	var s2 stringWrapper
	var n int64
	n, err = cdc.UnmarshalSizedReader(bytes.NewBuffer(b), &s2, 0)
	assert.Nil(t, err)
	assert.Equal(t, s1, s2)
	frameLengthBytes, msgLengthBytes, embedOverhead := 1, 1, 1
	assert.Equal(t, frameLengthBytes+msgLengthBytes+embedOverhead+len(s1.S), int(n))
}

func TestUnmarshalReaderSizeLimit(t *testing.T) {
	t.Parallel()

	cdc := amino.NewCodec()

	s1 := stringWrapper{"foo"}
	b, err := cdc.MarshalSized(s1)
	assert.Nil(t, err)
	t.Logf("MarshalSized(s) -> %X", b)

	var s2 stringWrapper
	var n int64
	_, err = cdc.UnmarshalSizedReader(bytes.NewBuffer(b), &s2, int64(len(b)-1))
	assert.NotNil(t, err, "insufficient limit should lead to failure")
	n, err = cdc.UnmarshalSizedReader(bytes.NewBuffer(b), &s2, int64(len(b)))
	assert.Nil(t, err, "sufficient limit should not cause failure")
	assert.Equal(t, s1, s2)
	frameLengthBytes, msgLengthBytes, embedOverhead := 1, 1, 1
	assert.Equal(t, frameLengthBytes+msgLengthBytes+embedOverhead+len(s1.S), int(n))
}

func TestUnmarshalReaderTooLong(t *testing.T) {
	t.Parallel()

	cdc := amino.NewCodec()

	type SimpleStruct struct {
		String string
		Bytes  []byte
		Time   time.Time
	}

	s := SimpleStruct{
		String: "hello",
		Bytes:  []byte("goodbye"),
		Time:   time.Now().UTC().Truncate(time.Millisecond), // strip monotonic and timezone.
	}

	b, err := cdc.MarshalSized(s)
	assert.Nil(t, err)
	t.Logf("MarshalSized(s) -> %X", b)

	var s2 SimpleStruct
	_, err = cdc.UnmarshalSizedReader(bytes.NewBuffer(b), &s2, 1) // 1 byte limit is ridiculous.
	assert.NotNil(t, err)
}

func TestUnmarshalBufferedWritesReads(t *testing.T) {
	t.Parallel()

	cdc := amino.NewCodec()
	buf := bytes.NewBuffer(nil)

	// Write 3 times.
	s1 := stringWrapper{"foo"}
	_, err := cdc.MarshalSizedWriter(buf, s1)
	assert.Nil(t, err)
	_, err = cdc.MarshalSizedWriter(buf, s1)
	assert.Nil(t, err)
	_, err = cdc.MarshalSizedWriter(buf, s1)
	assert.Nil(t, err)

	// Read 3 times.
	s2 := stringWrapper{}
	_, err = cdc.UnmarshalSizedReader(buf, &s2, 0)
	assert.Nil(t, err)
	assert.Equal(t, s1, s2)
	_, err = cdc.UnmarshalSizedReader(buf, &s2, 0)
	assert.Nil(t, err)
	assert.Equal(t, s1, s2)
	_, err = cdc.UnmarshalSizedReader(buf, &s2, 0)
	assert.Nil(t, err)
	assert.Equal(t, s1, s2)

	// Reading 4th time fails.
	_, err = cdc.UnmarshalSizedReader(buf, &s2, 0)
	assert.NotNil(t, err)
}

// A length prefix the sender never follows with bytes must not make
// UnmarshalSizedReader allocate the length it declares. Not parallel: it
// measures the process's allocations.
func TestUnmarshalSizedReaderAllocatesAsBytesArrive(t *testing.T) {
	cdc := amino.NewCodec()
	const maxSize = 1 << 20
	// The largest length the bound accepts after a 3-byte prefix.
	prefix := binary.AppendUvarint(nil, maxSize-3)
	require.Len(t, prefix, 3)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	var out []byte
	_, err := cdc.UnmarshalSizedReader(bytes.NewReader(prefix), &out, maxSize)
	runtime.ReadMemStats(&after)

	require.ErrorIs(t, err, io.EOF)
	allocated := after.TotalAlloc - before.TotalAlloc
	assert.Less(t, allocated, uint64(64<<10), "allocated %d bytes for a 3-byte input", allocated)
}

func TestUnmarshalSizedReaderSizes(t *testing.T) {
	t.Parallel()

	cdc := amino.NewCodec()
	// Amino adds a field tag and a 2-byte length to 4092-4094 and 8188-8190,
	// making messages of 4095-4097 and 8191-8193 bytes.
	for _, size := range []int{0, 1, 4092, 4093, 4094, 8188, 8189, 8190, 100_000, 1 << 20} {
		payload := bytes.Repeat([]byte{0xAB}, size)
		b, err := cdc.MarshalSized(payload)
		require.NoError(t, err)

		// One byte per Read, and a trailing byte that must stay unread.
		src := bytes.NewReader(append(b, 0xFF))
		var out []byte
		n, err := cdc.UnmarshalSizedReader(iotest.OneByteReader(src), &out, int64(len(b)))
		require.NoError(t, err, "size %d", size)
		assert.Equal(t, int64(len(b)), n, "size %d", size)
		assert.True(t, bytes.Equal(payload, out), "size %d", size)
		assert.Equal(t, 1, src.Len(), "size %d", size)
	}
}

// A stream that ends inside the payload reports io.EOF when no payload byte
// arrived and io.ErrUnexpectedEOF otherwise, as io.ReadFull does.
func TestUnmarshalSizedReaderTruncated(t *testing.T) {
	t.Parallel()

	cdc := amino.NewCodec()
	// A 16384-byte payload, read into buffers of 4096, 8192 and 16384 bytes.
	b, err := cdc.MarshalSized(bytes.Repeat([]byte{0xAB}, 16384-3)) // amino adds a field tag and a 2-byte length
	require.NoError(t, err)
	l, prefixLen := binary.Uvarint(b)
	require.EqualValues(t, 16384, l)
	for _, tc := range []struct {
		payloadBytes int
		want         error
	}{
		{0, io.EOF},
		{1, io.ErrUnexpectedEOF},
		{4096, io.ErrUnexpectedEOF}, // the first buffer is full
		{4097, io.ErrUnexpectedEOF},
		{8192, io.ErrUnexpectedEOF}, // the second buffer is full
	} {
		var out []byte
		_, err := cdc.UnmarshalSizedReader(bytes.NewReader(b[:prefixLen+tc.payloadBytes]), &out, 0)
		require.ErrorIs(t, err, tc.want, "cut after %d payload bytes", tc.payloadBytes)
	}
}

// With no maxSize, a length prefix of math.MaxInt64 or above is an error, not
// a makeslice panic.
func TestUnmarshalSizedReaderHugeLength(t *testing.T) {
	t.Parallel()

	cdc := amino.NewCodec()
	for _, l := range []uint64{math.MaxInt64, 1 << 63} {
		prefix := binary.AppendUvarint(nil, l)
		var out []byte
		assert.NotPanics(t, func() {
			_, err := cdc.UnmarshalSizedReader(bytes.NewReader(prefix), &out, 0)
			assert.Error(t, err)
		}, "length %d", l)
	}
}

func TestBoolPointers(t *testing.T) {
	t.Parallel()

	cdc := amino.NewCodec()
	type SimpleStruct struct {
		BoolPtrTrue  *bool
		BoolPtrFalse *bool
	}

	ttrue := true
	ffalse := false

	s := SimpleStruct{
		BoolPtrTrue:  &ttrue,
		BoolPtrFalse: &ffalse,
	}

	b, err := cdc.Marshal(s)
	assert.NoError(t, err)

	var s2 SimpleStruct
	err = cdc.Unmarshal(b, &s2)

	assert.NoError(t, err)
	assert.NotNil(t, s2.BoolPtrTrue)
	assert.NotNil(t, s2.BoolPtrFalse)
}

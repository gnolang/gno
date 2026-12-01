package discovery

import (
	"net"
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/amino"
	p2pTesting "github.com/gnolang/gno/tm2/pkg/internal/p2p"
	"github.com/gnolang/gno/tm2/pkg/p2p"
	"github.com/gnolang/gno/tm2/pkg/p2p/mock"
	"github.com/gnolang/gno/tm2/pkg/p2p/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestReceiveStopsPeerOnRefusedMessage sends a peer's message of each kind
// and checks which ones stop the peer, and that a message of another type is
// refused before its value decodes.
func TestReceiveStopsPeerOnRefusedMessage(t *testing.T) {
	t.Parallel()

	unparsed := &Response{Peers: []*types.NetAddress{{ID: types.GenerateNodeKey().ID()}}}

	cases := []struct {
		name    string
		msg     []byte
		stopErr string // empty where the peer stays
	}{
		{"request", amino.MustMarshalAny(&Request{}), ""},
		{"response", amino.MustMarshalAny(&Response{Peers: generateNetAddrs(t, maxPeersShared)}), ""},
		{"response with one peer", amino.MustMarshalAny(&Response{Peers: generateNetAddrs(t, 1)}), ""},
		{"empty message", nil, "buffer too small"},
		{"another type that does not decode", p2pTesting.MalformedMessage(16), errUnknownType.Error()},
		{"printable type URL one byte past the bound once quoted", p2pTesting.UnknownTypeURLMessage(maxErrTypeURLLen - 1), "type URL of length 255"},
		{"type URL in another field", append([]byte{0x12, 0x0d}, "/p2p.Response"...), "expected Any field 1"},
		{"value before the type URL", []byte{0x12, 0x02, 0x0a, 0x00}, "expected Any field 1"},
		{"response with no peers", amino.MustMarshalAny(&Response{}), errNoPeers.Error()},
		{"response with too many peers", amino.MustMarshalAny(&Response{Peers: generateNetAddrs(t, maxPeersShared+1)}), errTooManyPeers.Error()},
		{"response with an address that does not parse", amino.MustMarshalAny(unparsed), types.ErrHostnameNotIP.Error()},
	}

	for _, tc := range cases {
		var (
			stops []error
			dials []*types.NetAddress
		)

		r := NewReactor(newTestStore(t))
		r.SetSwitch(&mockSwitch{
			peersFn: func() p2p.PeerSet { return &mockPeerSet{} },
			stopPeerForErrorFn: func(_ p2p.PeerConn, err error) {
				stops = append(stops, err)
			},
			dialPeersFn: func(addrs ...*types.NetAddress) {
				dials = append(dials, addrs...)
			},
			dialPeersSharedByFn: func(_ p2p.PeerConn, addrs ...*types.NetAddress) {
				dials = append(dials, addrs...)
			},
		})

		r.Receive(Channel, &mock.Peer{}, tc.msg)

		if tc.stopErr == "" {
			assert.Empty(t, stops, tc.name)
			continue
		}

		require.Len(t, stops, 1, tc.name)
		assert.ErrorContains(t, stops[0], tc.stopErr, tc.name)
		assert.Empty(t, dials, tc.name)
	}
}

// TestChannelCapacityFitsLargestResponse builds the largest Response a peer
// sends, and delivers a message at the channel's capacity and one byte more.
func TestChannelCapacityFitsLargestResponse(t *testing.T) {
	t.Parallel()

	// The longest host and port, with IDs at the gno.land prefix, decodes and
	// validates
	resp := &Response{Peers: generateNetAddrs(t, maxPeersShared)}
	for _, addr := range resp.Peers {
		addr.IP = net.ParseIP("ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff")
		addr.Port = 65535
	}

	msg, err := decodeMsg(amino.MustMarshalAny(resp))
	require.NoError(t, err)
	require.NoError(t, msg.ValidateBasic())

	// An ID under an 83-character prefix, which a chain can set, fits
	// maxAddressBytes and leaves the envelope's allowance unused
	for _, addr := range resp.Peers {
		addr.ID = types.ID(strings.Repeat("g", 83+39))
	}

	assert.LessOrEqual(t, len(amino.MustMarshalAny(resp)), maxPeersShared*maxAddressBytes+64)

	const capacity = 6214

	require.NoError(t, p2pTesting.Deliver(t, *descriptor, capacity))
	require.ErrorContains(t, p2pTesting.Deliver(t, *descriptor, capacity+1), "exceeds available capacity")
}

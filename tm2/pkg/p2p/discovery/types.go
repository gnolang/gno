package discovery

import (
	"fmt"
	"strconv"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/errors"
	"github.com/gnolang/gno/tm2/pkg/p2p/types"
)

var (
	errNoPeers      = errors.New("no peers received")
	errTooManyPeers = errors.New("too many peers received")
	errUnknownType  = errors.New("not a discovery message type")
)

// maxErrTypeURLLen bounds the quoted type URL errUnknownType carries
const maxErrTypeURLLen = 256

// Message is the wrapper for the discovery message
//
// Only this package's types have assertMessage, so amino refuses a registered
// type of any other package before decoding it, and neither its decode error
// nor its ValidateBasic error, either of which can quote what a peer sent at
// any length, reaches the log.
type Message interface {
	ValidateBasic() error
	assertMessage()
}

func (*Request) assertMessage()  {}
func (*Response) assertMessage() {}

// decodeMsg decodes a Request or a Response, and refuses any other type
// before its value decodes, and a message with no type URL, which
// UnmarshalAny decodes to a nil Message
func decodeMsg(bz []byte) (Message, error) {
	fnum, typ, n, err := amino.DecodeFieldNumberAndTyp3(bz)
	if err != nil {
		return nil, err
	}

	// The type URL is the Any's first field. A message opening on another
	// field is left to UnmarshalAny, which refuses it before reading a value
	if fnum == 1 && typ == amino.Typ3ByteLength {
		typeURL, _, err := amino.DecodeString(bz[n:])
		if err != nil {
			return nil, err
		}

		if typeURL != requestTypeURL && typeURL != responseTypeURL {
			return nil, unknownTypeError(typeURL)
		}
	}

	var msg Message
	if err := amino.UnmarshalAny(bz, &msg); err != nil {
		return nil, err
	}

	return msg, nil
}

// unknownTypeError returns errUnknownType quoting typeURL, or giving its
// length where the quoted form is longer than maxErrTypeURLLen
func unknownTypeError(typeURL string) error {
	// A peer's type URL can be as long as the message, so a long one is never
	// quoted, and quoting writes a byte as up to four, so the quote is measured
	if len(typeURL) <= maxErrTypeURLLen {
		if quoted := strconv.Quote(typeURL); len(quoted) <= maxErrTypeURLLen {
			return fmt.Errorf("%w, %s", errUnknownType, quoted)
		}
	}

	return fmt.Errorf("%w, type URL of length %d", errUnknownType, len(typeURL))
}

// Request is the peer discovery request.
// It is empty by design, since it's used as
// a notification type
type Request struct{}

func (r *Request) ValidateBasic() error {
	return nil
}

// Response is the peer discovery response
type Response struct {
	Peers []*types.NetAddress // the peer set returned by the peer
}

func (r *Response) ValidateBasic() error {
	// Make sure at least some peers were received
	if len(r.Peers) == 0 {
		return errNoPeers
	}

	// Make sure no more peers were received than the protocol shares.
	// Every address here is queued for dialing
	if len(r.Peers) > maxPeersShared {
		return errTooManyPeers
	}

	// Make sure the returned peer dial
	// addresses are valid
	for _, peer := range r.Peers {
		if err := peer.Validate(); err != nil {
			return err
		}
	}

	return nil
}

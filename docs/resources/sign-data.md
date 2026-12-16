# Sign-data: proving control of an address off-chain

A service that needs to know an address belongs to its visitor, to reserve a
name, link an account or open a session, hands out a text, its challenge, and
asks for a signature over it. A sign-data proof is that signature, over a
document that binds it to one chain, one service and one use, and that can never
be broadcast as a transaction.

This page specifies the document, the proof that carries it, and what a wallet
and a verifier each check. `std.SignDataPayload` builds the document's bytes,
`std.VerifySignDataProof` checks a proof, and `gnokey sign-data` and
`gnokey verify-data` do both from the command line (see
[Using the `gnokey` wallet](../users/using-gnokey.md#proving-you-control-an-address)).

## The document

The signer signs a transaction sign document with every field fixed but the
chain id and its single message, `sign/MsgSignData`:

```json
{"account_number":"0","chain_id":"<chain id>","fee":{"amount":[],"gas":"0"},"memo":"",
 "msgs":[{"type":"sign/MsgSignData","value":{"data":"<the text>",
  "origin":"<origin>","purpose":"<purpose>","signer":"<address>"}}],"sequence":"0"}
```

The bytes signed are that JSON with its keys sorted and no spaces. In its
strings, `"`, `\` and the line feed are written `\"`, `\\` and `\n`, `<`, `>`
and `&` are written `\u003c`, `\u003e` and `\u0026`, and every other character
is written as itself, in UTF-8. No other field may appear, and none may be left
out.

| Field | Holds |
|-------|-------|
| `chain_id` | the chain the proof is for: a proof made on one network is none on another (see below) |
| `signer` | the address, in bech32 |
| `data` | the text the user reads (see below) |
| `origin` | the service the proof is for (see below) |
| `purpose` | what the proof is for, as the service names it (see below) |

The message is written as `{"type", "value"}`. A node rebuilds a transaction's
sign bytes from the decoded transaction, and writes every message there as
`{"@type": ...}`, so no transaction's sign bytes are a sign-data document's. The
root keys are a transaction sign document's on purpose: a hardware wallet that
signs transactions in this JSON signs a proof the same way, and `origin` and
`purpose` sit inside the message rather than at the root so that such a device
does not refuse the document.

### `chain_id`

The chain id is 1 to 50 ASCII letters, digits, and `.`, `_`, `/` or `-`: the
characters of a `purpose`, for the same reasons, and the length a genesis file
allows. A proof cannot be made for a chain whose id holds anything else.

### `data`

The data is the text the user reads before signing, typically the service's
challenge, and only text: a proof is over words the user can read, never over
bytes a requester chose. A service that needs a nonce or a hash in it writes
them as text, in hex for instance.

It is non-empty UTF-8 with no control character other than the line feed
(U+000A), and none of U+2028, U+2029 and U+FFFD. JSON encoders disagree on how
to write the first two: Go writes U+2028 as `\u2028` where JavaScript leaves it
as it is, and encoders do not all write control characters alike. Without them,
every encoder that escapes `<`, `>` and `&` as above writes the same bytes, and
a wallet shows the text as it is, with no control character acting on the
screen. A text holding a tab or a carriage return, such as one with Windows
line endings, is refused rather than rewritten.

U+FFFD is what some JSON parsers, Go's among them, put in place of a lone
surrogate (`\ud800`) or a malformed UTF-8 byte, where others keep the surrogate
or replace several bytes at once. Were it allowed, a verifier could accept a
proof whose text another parser reads differently.

### `origin`

The origin is written as a browser serializes a web page's origin
(`location.origin`), for the hosts listed below, so that one service has one
origin and a verifier compares it as a string:

- `scheme://host[:port]`, and nothing after: no path, not even `/`, no query,
  no fragment, no user info;
- the scheme in lowercase;
- the host a lowercase DNS name in ASCII, an internationalized one in its
  `xn--` form, an IPv4 address in dotted decimal, or an IPv6 address in
  brackets, in its shortest form; a name whose last label is a number, in
  decimal or `0x` hex, is an IPv4 address to a browser, so it must be one in
  dotted decimal;
- the port only when it is not the scheme's default (443 for `https` and
  `wss`, 80 for `http` and `ws`, 21 for `ftp`), without leading zeros;
- at most 256 bytes.

`https://gno.land`, `http://localhost:8888` and `http://[::1]:26657` are
origins; `https://gno.land/`, `https://Gno.land` and `https://gno.land:443` are
not, and are refused rather than rewritten.

The hosts are narrower than a browser's on purpose. A browser also accepts, for
instance, a name with an underscore (`my_service`) or a final dot
(`example.com.`), and an IPv4-mapped IPv6 address (`[::ffff:c000:280]`). These
are refused, so a service needs another host name to use sign-data.

**A wallet takes the origin from the requester, never from the request.** For a
web page that is the page's origin as the browser reports it. A requester that
is not a web page needs an equivalent the wallet establishes itself. A wallet
that cannot see the requester, such as `gnokey`, has its user give the origin,
and tells them to copy it from the browser's address bar. A proof whose origin
the requester chose binds nothing.

### `purpose`

The purpose names the use, such as `auth/SignIn` or `username/Reserve`. It is
1 to 64 ASCII letters, digits, and `.`, `_`, `/` or `-`. A wallet shows it as
it is, so it holds no space, line break, control or look-alike character with
which a requester could reshape the approval screen. A service gives each use a
purpose of its own: a proof made to sign in is then no proof for a transfer of
a name.

## The proof

A proof is the document, as a JSON object, with the signer's public key and the
signature:

```json
{
  "signed": { ...the document... },
  "signature": {
    "pubKey": {"typeUrl": "/tm.PubKeySecp256k1", "value": "<base64 of the compressed key>"},
    "signature": "<base64 of the 64 bytes R||S>"
  }
}
```

Only a secp256k1 key signs a proof.

## Signing

Before signing, a wallet shows the user the origin, the purpose, the chain, the
signing address, and the whole text, and says that nothing goes on chain. The
text is the requester's, and may hold characters that reorder or hide part of
it. The wallet shows them visibly rather than letting them act: every
bidirectional control (U+061C, U+200E, U+200F, U+202A to U+202E, U+2066 to
U+2069), and the invisible characters, such as the zero-width ones and the tags
(U+E0000 to U+E007F). They are not refused, since some languages and emoji need
a few of them. The wallet signs only a document built from those values, with
the origin it established itself.

## Verifying

A verifier rebuilds the canonical bytes from the values of `signed` and checks
the signature over them, so that `signed` may reach it in any key order,
spacing or string escaping. It then checks that:

- `signed`, sorted and compacted, equals the rebuilt bytes, and no object in
  the proof repeats a key, even in another case: nothing but the canonical
  document passes for one;
- the key is `signer`'s;
- `chain_id`, `origin` and `purpose` are the ones it expects;
- `data` is a challenge it handed out to this same session, has not expired and
  has not been used.

`std.VerifySignDataProof` makes the first two checks and returns the values for
the service to compare. Checking the signature alone is not enough: any
signature the key ever made would then pass for a proof.

A proof stays valid forever, and one proof can be written in many byte forms.
A service therefore refuses a replay by its challenge, never by the proof's
bytes: it hands out a fresh, unpredictable challenge, ties it to the visitor's
session, gives it an expiry, and accepts it once, from that session only.
Otherwise whoever gets hold of an unused proof could present it from a session
of their own.

## The earlier format

An earlier version of this format signed ADR-036's `{signer, data}` with the
chain id, and nothing else, in the message, the data in base64. Its proofs are
refused by `std.VerifySignDataProof`, since a proof without `origin` and
`purpose` binds neither the service nor the use.

The two can be told apart: only the current document's message carries
`origin`. While wallets still produce the earlier one, a service that has to
accept it does so knowingly, writing its own origin and the use into the
challenge text and checking them there, and stops once its users' wallets have
moved on.

## Test vectors

`tm2/pkg/std/signdata_test.go` pins the bytes and the signatures of
`gnoland-1` proofs, for the origin `https://gno.land` and the purpose
`auth/SignIn`, from the key of gnoland's default test mnemonic. One of their
texts holds every character the document escapes. The signatures
come from another implementation, `@cosmjs/amino`, so that an implementation
checked against them agrees with more than itself.

# Querying On-Chain State (JSON APIs)

Gno.land exposes ABCI query endpoints for programmatic access to on-chain
state from frontends, explorers, and developer tools. For text-oriented
queries, see [Interacting with gnokey](../users/interact-with-gnokey.md#querying-a-gnoland-network).

All endpoints are accessed via `ABCIQuery` with path `vm/<endpoint>` and a
`-data` payload. They return Amino JSON, except `vm/qobject_binary`, which
returns Amino binary.

## Endpoints

| Endpoint | Data | Returns |
|---|---|---|
| `vm/qeval_json` | `<pkgpath>.<Expr>` | Amino JSON of the evaluated expression |
| `vm/qpkg_json` | `<pkgpath>` | Named top-level variables of a package |
| `vm/qobject_json` | `<objectid>` | A persisted object and its ObjectID in JSON |
| `vm/qtype_json` | `<typeid>` | Type definition (struct fields, etc.) |
| `vm/qobject_binary` | `<objectid>` | The same object as `vm/qobject_json`, in Amino binary |

### `vm/qeval_json`

Evaluates an expression in read-only mode and returns the result as Amino JSON
instead of a printed string. This is the JSON counterpart to `vm/qeval`.

```bash
gnokey query vm/qeval_json --data 'gno.land/r/demo/counter.GetCounter()'
```

```json
[{"T":{"@type":"/gno.PrimitiveType","value":"32"},"V":{"@type":"/gno.StringValue","value":"10"}}]
```

The response is an array of `TypedValue` objects — one per return value. See
[Amino JSON format](#amino-json-format) below.

### `vm/qpkg_json`

Returns the named top-level variables of a package as an object with `names`
and `values` arrays. This is the entry point for exploring a package's state.

```bash
gnokey query vm/qpkg_json --data 'gno.land/r/demo/counter'
```

```json
{
  "names": ["counter", "Increment", "Render"],
  "values": [
    {"T":{"@type":"/gno.PrimitiveType","value":"32"},"V":{"@type":"/gno.StringValue","value":"10"}},
    {"T":{"@type":"/gno.FuncType", ...},"V":{"@type":"/gno.FuncValue", ...}},
    {"T":{"@type":"/gno.FuncType", ...},"V":{"@type":"/gno.FuncValue", ...}}
  ]
}
```

Each entry in `values` corresponds to the same index in `names`. Variables that
hold persisted objects (structs, slices, maps, etc.) will contain a `RefValue`
with an `ObjectID` that can be drilled into with `vm/qobject_json`.

### `vm/qobject_json`

Retrieves a persisted object by its ObjectID. Pass an ObjectID from a
`RefValue` in the response to `vm/qpkg_json` or another object query.

```bash
gnokey query vm/qobject_json --data '<objectid>'
```

```json
{
  "objectid": "0ae25e4d2c9158b5d67d7ef016a2c53980c20f33:12",
  "value": {
    "@type": "/gno.StructValue",
    "Fields": [
      {
        "T": {"@type": "/gno.PrimitiveType", "value": "16"},
        "V": {"@type": "/gno.StringValue", "value": "deepest"}
      }
    ]
  }
}
```

The example omits object metadata. The `value` field holds the exported
object as Amino JSON. A pointer query can return a `HeapItemValue` containing
a `RefValue`. Query that reference's ObjectID to fetch the underlying object.

For a named struct, keep the `RefType.ID` from the
referring value's type (`T`, or `T.Elt` for a pointer). Pass that ID to
`vm/qtype_json` and match the field names to the entries in `Fields` by index.

### `vm/qtype_json`

Retrieves a type definition by its TypeID. Primarily used to resolve struct
field names for objects returned by `vm/qobject_json`.

```bash
gnokey query vm/qtype_json --data 'gno.land/p/demo/avl.Node'
```

```json
{
  "typeid": "gno.land/p/demo/avl.Node",
  "type": {
    "@type": "/gno.DeclaredType",
    "PkgPath": "gno.land/p/demo/avl",
    "Name": "Node",
    "Base": {
      "@type": "/gno.StructType",
      "Fields": [
        {"Name": "key", "Type": {"@type": "/gno.PrimitiveType", "value": "16"}},
        {"Name": "value", "Type": {"@type": "/gno.InterfaceType"}},
        {"Name": "height", "Type": {"@type": "/gno.PrimitiveType", "value": "256"}},
        {"Name": "size", "Type": {"@type": "/gno.PrimitiveType", "value": "32"}},
        {"Name": "leftNode", "Type": {"@type": "/gno.PointerType", ...}},
        {"Name": "rightNode", "Type": {"@type": "/gno.PointerType", ...}}
      ],
      ...
    },
    ...
  }
}
```

### `vm/qobject_binary`

Takes the same ObjectID as `vm/qobject_json`. The response data is the raw
Amino binary output of `amino.MarshalAny` for the exported object. Only the
JSON form wraps the result in `objectid` and `value` fields. `gnokey query`
prints the bytes in its `data:` output without decoding them. Use a client
with Gno's Amino type registry to decode the payload.

## Amino JSON Format

The JSON endpoints use Amino, Gno's native type serialization. Expression
results, package variables, and struct fields use `TypedValue`, which can
contain up to three fields.

| Field | Description |
|---|---|
| `T` | Type descriptor with an `@type` discriminator |
| `V` | Value payload (strings, structs, refs, etc.) |
| `N` | Base64-encoded 8-byte little-endian numeric value (for primitives) |

### Type discriminators (`T.@type`)

| `@type` | Kind |
|---|---|
| `/gno.PrimitiveType` | bool, int, uint, string, etc. (value is the numeric kind ID) |
| `/gno.PointerType` | Pointer to another type |
| `/gno.ArrayType` | Fixed-length array |
| `/gno.SliceType` | Slice |
| `/gno.StructType` | Struct with named fields |
| `/gno.MapType` | Map |
| `/gno.FuncType` | Function signature |
| `/gno.InterfaceType` | Interface |
| `/gno.DeclaredType` | Named type wrapping a base type |
| `/gno.RefType` | Lazy reference to a type (resolved via `qtype_json`) |

### Value discriminators (`V.@type`)

| `@type` | Description |
|---|---|
| `/gno.StringValue` | String value |
| `/gno.StructValue` | Inline struct fields |
| `/gno.ArrayValue` | Inline array elements |
| `/gno.SliceValue` | Slice with base/offset/length/maxcap |
| `/gno.PointerValue` | Pointer to a value |
| `/gno.MapValue` | Map with key-value list |
| `/gno.FuncValue` | Function closure |
| `/gno.RefValue` | Reference to a persisted object (has `ObjectID`) |
| `/gno.TypeValue` | Reified type |

### Primitive type IDs

The `PrimitiveType` value field is a numeric ID (powers of 2):

| ID | Type | ID | Type |
|---|---|---|---|
| 4 | bool | 2048 | uint |
| 16 | string | 4096 | uint8 |
| 32 | int | 8192 | uint16 |
| 64 | int8 | 32768 | uint32 |
| 128 | int16 | 65536 | uint64 |
| 512 | int32 | 1048576 | float32 |
| 1024 | int64 | 2097152 | float64 |

Primitive values are encoded in the `N` field as base64 of an 8-byte
little-endian integer (for numerics and bool), or in the `V` field as a
`StringValue` (for strings, and for int/uint which may exceed 64 bits).

### Lazy references

Large or nested values are not inlined — they are replaced with `RefValue`:

```json
{"V": {"@type": "/gno.RefValue", "ObjectID": "0186fce2...:4"}}
```

Use `vm/qobject_json` with the `ObjectID` to fetch the object's contents.

Similarly, declared types may appear as `RefType`:

```json
{"T": {"@type": "/gno.RefType", "ID": "gno.land/p/demo/avl.Node"}}
```

Use `vm/qtype_json` with the `ID` to resolve the type definition.

## Traversal Pattern

A typical client traverses the state tree as follows:

1. **`vm/qpkg_json`** — get named package variables
2. For each variable with a `RefValue`, call **`vm/qobject_json`** with its `ObjectID`
3. For a named struct, call **`vm/qtype_json`** with the `RefType.ID` from the value that supplied the ObjectID, then match fields by index
4. Repeat step 2 recursively for nested `RefValue` references

This lazy-loading pattern avoids transferring the entire object graph upfront.

## Client Libraries

- **[@gnojs/amino](../../misc/gnojs/)** — TypeScript library that decodes Amino JSON into a navigable tree of `StateNode` objects. Handles all value types, primitive decoding, and struct field name resolution.
- **[gnoclient](https://gnolang.github.io/gno/github.com/gnolang/gno/gno.land/pkg/gnoclient.html)** — Go client (use `ABCIQuery` with the paths above)
- **[gno-js-client](https://github.com/gnolang/gno-js-client)** / **[tm2-js-client](https://github.com/gnolang/tm2-js-client)** — JavaScript/TypeScript clients for RPC access

## See Also

- [Interacting with gnokey](../users/interact-with-gnokey.md#querying-a-gnoland-network) — text-oriented query endpoints (`vm/qrender`, `vm/qfile`, `vm/qeval`, etc.)
- [RPC clients](rpc-clients.md) — client library overview
- [JSON-RPC endpoints](../resources/rpc-endpoints.md) — the transport that carries these queries

# Query export estimates for emitted bytes

## Context

The query export walk bounds response construction before amino serialization.
Its estimate omitted closure source locations and counted some strings before
JSON escaping, allowing these values to pass the estimate and reach the final
response cap only after serialization. This path does not participate in consensus.

## Decision

Charge source location package paths and file names in function and block exports,
plus a constant for the RefNode around them (type tag, field names, span numbers)
and one for the function value fields no string covers (ObjectInfo, booleans,
field names). Charging the strings alone left a slice of closures estimated at
about 30% of its JSON size. Count string values, struct tags, and type IDs using the emitted string length of
Go's default JSON encoding, including quotes and HTML escaping, without
allocating the encoded string. Keep the remaining estimates and limits unchanged.

## Alternatives

- Count strings at six times their original size: simpler, but whether it
  refuses answers that fit the response cap depends on the ratio between the
  export budget and the response cap, so it breaks if either changes.
- Reject leaves exceeding the output cap before amino: limits individual leaves
  but does not cover the aggregate size of repeated smaller values and metadata.
- Charge ObjectInfo for every exported object, not only function values: arrays,
  structs, maps and heap items emit one too. Left for a follow-up, since it moves
  the estimate of every object-bearing result rather than the closure shape.

## Consequences

Queries with large escaped strings or repeated source metadata may be rejected
earlier. The estimate remains approximate for the rest of the exported structure,
so the final response cap remains necessary. JSON string counting must stay aligned
with the standard library's encoding rules.

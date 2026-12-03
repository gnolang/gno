# ADR: Bound MConnection socket writes

## Context

A peer that stops reading can block an outbound socket write indefinitely.
The send routine also handles ping/pong liveness, so it cannot detect an
unresponsive peer while blocked. Queued payloads remain retained with the connection.

## Decision

Wrap the buffered writer's underlying connection with a writer that sets a fresh
write deadline of `PongTimeout` before each write. This covers packet writes,
control packets, buffered flushes, and graceful draining without another setting.
Failure to set a deadline is a write failure.

Treat flush errors as fatal and stop the connection through the existing error
path. A write error is never retried: the buffered writer's error is sticky, and
an encrypted connection may already have advanced its frame nonce. A flush or
packet write that fails because the connection was already stopped locally is
logged, but not reported as a peer error; `recvRoutine` does not report it either.

## Alternatives considered

- A separate progress-watchdog goroutine could close stalled connections, but
  requires progress tracking and additional shutdown coordination.
- Ping/pong timeouts alone cannot interrupt the send routine's blocked write.
- A separate timeout setting adds configuration for the same liveness bound.

## Consequences

Each underlying connection write is bounded independently of ping processing.
Slow peers can be disconnected during writes, including graceful shutdown;
pending messages cannot be guaranteed delivery after a write failure. This bounds
individual writes, not total drain time when writes continue to succeed.
A single write carries up to one write buffer, so the deadline also implies a
minimum read rate of one write buffer per `PongTimeout`; at the defaults that is
far below any working link.

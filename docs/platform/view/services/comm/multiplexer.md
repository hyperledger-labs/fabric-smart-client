# Multiplexed WebSocket provider specification

## Overview

The `MultiplexedProvider` allows multiple logical P2P streams to share a single
physical WebSocket connection. This reduces the overhead of establishing new
TCP/TLS connections for every logical session between peers.

## Architecture

### Components

1. **MultiplexedProvider**: Manages the lifecycle of physical connections
   (`multiplexedClientConn` / `multiplexedServerConn`). It maintains a registry
   of active client connections keyed by remote address and peer ID, so a
   connection whose server certificate was verified for one peer never carries a
   stream for another.
2. **Physical Connection** (`multiplexedBaseConn`): Wraps a standard
   `websocket.Conn` (the server side upgrades with 1024-byte read and write
   buffers; the client side uses the gorilla dialer defaults). It runs a read
   loop (`readIncoming`) that demultiplexes incoming messages.
3. **Sub-Connection** (`subConn`): Represents a logical stream. It has a unique
   `ID` scoped to the physical connection and a 100-slot message buffer, so one
   slow stream holds up the others on the same physical connection for at most
   5 seconds, or half the keepalive timeout if that is shorter (see **Bounded
   Delivery** below).
4. **Stream Wrapper** (`ws.stream`): Implements `P2PStream` of
   `platform/view/services/comm/driver`. It handles context cancellation,
   returns `websocket.ErrCloseSent` on closed writes, and ensures atomic framing
   (via `delimitedReader`).

### Diagram

```mermaid
graph TD
    accTitle: WebSocket multiplexer
    accDescr: The MultiplexedProvider manages one physical WebSocket connection, whose readIncoming loop demultiplexes the frames to the sub-connections 1 to N.
    Provider[MultiplexedProvider]

    subgraph "Physical Layer"
        PConn[Physical WebSocket Conn]
        ReadLoop[readIncoming Loop]
    end

    subgraph "Logical Layer"
        Sub1[SubConn 1]
        Sub2[SubConn 2]
        SubN[SubConn N]
    end

    Provider -->|Manages| PConn
    PConn --> ReadLoop
    ReadLoop -->|Demultiplexes| Sub1
    ReadLoop -->|Demultiplexes| Sub2
    ReadLoop -->|Demultiplexes| SubN
```

## Protocol

### Multiplexed message

All messages sent over the physical WebSocket are JSON-encoded
`MultiplexedMessage` structures.

```go
type MultiplexedMessage struct {
    ID  string `json:"id"`  // The ID of the sub-connection
    Msg []byte `json:"msg"` // The payload (Base64 encoded by JSON)
    Err string `json:"err"` // Error signal (e.g., "EOF" or custom error)
}
```

### Handshake & stream establishment

1. **Physical Connection**: Established via standard HTTP/HTTPS upgrade to
   WebSocket. With TLS, the client keeps the connection only if the server's
   verified certificate belongs to the dialed `PeerID`, and caches it under the
   address and that `PeerID`.
2. **Logical Stream Creation (Client)**:
   - Allocates a new unique `ID`.
   - Sends a `MultiplexedMessage` with `ID` and `Msg` containing the
     `StreamMeta` (JSON).
   - `StreamMeta` contains: `ContextID`, `SessionID`, `PeerID` (sender's
     identity), and `SpanContext`.
3. **Logical Stream Acceptance (Server)**:
   - Receives the first message for a new `ID`.
   - Unmarshals `Msg` as `StreamMeta`.
   - **Identity Binding Check**: Verifies that `StreamMeta.PeerID` matches the
     `expectedPeerID` derived from the TLS certificate of the physical
     connection.
   - If valid, creates a `subConn` and invokes the registered handler **in a
     separate goroutine**.
   - The sub-connection is automatically closed when the handler function
     returns.
   - If invalid, sends an error back and closes the physical connection
     (security violation).

### Data transfer

- **Write**: The `subConn` uses a `delimitedReader` accumulator to ensure that
  each application-level frame (including varint length) is sent as a **single,
  complete WebSocket binary message**. This prevents partial frames from being
  misinterpreted by the remote peer.
- **Read**: The `readIncoming` loop receives a `MultiplexedMessage`, looks up
  the `subConn` by `ID`, and delivers the `Msg` to the sub-connection's channel.

### Connection closure

1. **Sub-Connection Close**:
   - Local: the stream's `Close` cancels the stream context and calls
     `subConn.Close()`, which sends a `MultiplexedMessage` with `Err: "EOF"` to
     the remote peer. Subsequent writes return `websocket.ErrCloseSent`.
   - Remote: A message with `Err != ""` is received. The local `subConn` is
     closed, and the reader of the stream gets `io.EOF`.

2. **Physical Connection Close**:
   - Occurs on network error, explicit `Kill()`, or security violation.
   - Closes the underlying WebSocket.
   - Closes **all** active `subConn`s.
   - Cancels the `Context` associated with each stream.

## Error handling

| Scenario                              | Action                                                                                       | Consequence                                                                             |
| :------------------------------------ | :------------------------------------------------------------------------------------------- | :-------------------------------------------------------------------------------------- |
| **Malformed JSON** (Physical)         | Log error, return from loop.                                                                 | Implementation kills the physical connection. This is necessary for protocol integrity. |
| **Unknown ID** (Server)               | Treat as new stream request.                                                                 | Tries to parse as `StreamMeta`.                                                         |
| **Unknown ID** (Client)               | Log warning and drop.                                                                        | Late messages for closed streams are ignored.                                           |
| **Identity Mismatch**                 | Log error, send error frame.                                                                 | **MUST** kill physical connection (prevent spoofing).                                   |
| **Server Identity Mismatch** (Client) | Close the new physical connection; `NewClientStream` returns `peer identity binding failed`. | Nothing is cached and no stream opens.                                                  |
| **Max SubConns Reached**              | Send error frame.                                                                            | Reject new stream, keep physical connection alive.                                      |
| **SubConn Read Timeout**              | N/A                                                                                          | Handled by `Stream` layer logic via read deadlines.                                     |

## Concurrency model

- **Physical Write Lock**: A single mutex protects writes to the physical
  WebSocket (`writeMu`).
- **Clients Map Lock**: `MultiplexedProvider.mu` protects the map of active
  physical connections.
- **SubConns Map Lock**: `multiplexedBaseConn.mu` (RWMutex) protects the
  registry of logical streams.
- **Asynchronous Handlers**: Server handlers are decoupled from the physical
  read loop via goroutines, ensuring a single slow stream doesn't block the
  entire physical connection.
- **Bounded Delivery**: If a sub-connection's buffer is full, `deliver` waits up
  to 5 seconds for its reader to take the frame, so a reader that falls behind
  during a burst but keeps reading loses nothing. If the reader takes nothing in
  that time, or the sub-connection closes, `deliver` returns false and the read
  loop closes that sub-connection. While `deliver` waits, the read loop serves
  no other sub-connection and answers no ping. With keepalive enabled, the wait
  is therefore at most half of `timeout`; a longer wait delays the pong past the
  peer's timeout, and the peer closes the whole connection. A ping that arrives
  during several waits in a row can still miss the peer's timeout. A reader that
  keeps taking each frame just within the wait sets the pace of every
  sub-connection on the physical connection for as long as it reads that slowly.

## Known issues / invariants

1. **Race Condition (New Stream)**: A client may send data immediately after the
   `StreamMeta` packet. If the server is slow to process the `StreamMeta`, it
   must not drop the subsequent data packets or treat them as invalid new stream
   requests.
2. **Late Messages**: Messages for closed streams (zombies) must be safely
   dropped without killing the physical connection.

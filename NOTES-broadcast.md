# Notes: Broadcast (Gossip Glomers challenge 3)

This is a spec to implement against, not a solution — no code below, just
the problem, the pieces available to solve it, and the design tradeoffs
worth understanding before writing anything.

## What the challenge actually requires

Nodes receive two kinds of client requests:

- `broadcast {message: <int>}` — record this value.
- `read {}` — return every value this node knows about, as a list.

There's also a `topology {topology: {node_id: [neighbor_ids]}}` message
sent once at startup, suggesting which nodes should talk to which.

The correctness property Maelstrom checks is: once a `broadcast` for value
`v` has been acknowledged (`broadcast_ok`) to a client, a `read` issued
against *any* node — not just the one that received the broadcast — must
eventually include `v`. "Eventually" is doing real work in that sentence:
it doesn't have to be instant, but it can't just never happen, and it can't
depend on the network staying reliable.

A node that only stores what it's told directly (which is what the current
`handleBroadcast`/`handleRead` in `maelstrom-broadcast/main.go` do — append
to a local `[]int`, read the same local `[]int`) satisfies this only when
there's exactly one node. With more than one node, a value broadcast to
`n0` is invisible to a `read` on `n1` unless `n0` actively tells `n1` about
it. That's the entire gap: nothing currently forwards a received value to
any other node.

## Why the topology matters (and why it's currently discarded)

`handleTopology` in the current code accepts the topology message and
replies `topology_ok`, but never stores it — the adjacency list Maelstrom
hands over is thrown away. That's fine *only* if the plan is to ignore it
and pick a different fixed strategy (e.g. broadcast to every other node
regardless of what the topology says, which is allowed — the topology is a
suggestion, not a requirement). But if the plan is to gossip only to
"neighbors" per the topology (which is where the message-count savings in
the later, higher-scoring variants of this challenge come from), the
topology needs to be parsed and kept on the `Server` struct at receipt
time, keyed by node ID, so a later `broadcast` handler can look up "who do
I forward to."

## Client-library primitives to reach for

The `demo/go` library (`maelstrom.Node`, in `maelstrom/demo/go/node.go`)
already exposes what's needed — none of it is currently used by the
broadcast handlers:

- **`Node.NodeIDs() []string`** — the full list of node IDs in the cluster,
  in the same order on every node. Useful as a fallback or a way to compute
  "everyone except me" if not using the given topology.
- **`Node.Send(dest string, body any) error`** — fire-and-forget: serialize
  `body`, address it to `dest`, write it to stdout. No response tracking.
  This is the primitive a value-forwarding message to a peer would be
  built on.
- **`Node.RPC(dest string, body any, handler HandlerFunc) error`** — like
  `Send`, but registers `handler` to be invoked when a reply carrying a
  matching `in_reply_to` arrives. This is what tracks whether a peer
  actually acknowledged a forwarded value, which is what retry logic needs
  to key off of. (There's also `Node.SyncRPC`, a blocking wrapper over
  `RPC` using a channel — worth knowing about, but a synchronous wait per
  peer per broadcast would serialize fan-out and hurt latency; async `RPC`
  with a callback is the better fit here.)

## The core design problem: at-least-once delivery needs dedup

Maelstrom's simulated network can drop, delay, or reorder messages. That
means a "send it once and hope" approach is not enough — a dropped
forwarding message is a value that silently never reaches some node,
which fails the correctness check the moment a `read` happens to land on
that node during the test window. The standard fix is **retry until
acknowledged**: keep resending a forwarded value to a peer (on a timer, or
triggered by a timeout on the pending RPC) until that peer's `broadcast_ok`
comes back, then stop.

Retrying introduces the flip side of the same problem: a peer might
receive the same value more than once — either because an ack was itself
lost (peer got the value, acked, but the ack didn't make it back, so the
sender retries a value the peer already had) or because it arrived via two
different forwarding paths in a denser topology. The receiving side needs
to be idempotent about it — recognize a value it's already recorded and
not re-forward it again indefinitely, or gossip can cascade forever. A set
rather than a list for local storage is the natural fit: checking "have I
already seen this value" before storing-and-re-forwarding is what actually
bounds the gossip, not just what dedupes the `read` output.

## The efficiency dimension (what the later parts of this challenge grade on)

Passing the base workload is one bar; the challenge's later variations
specifically measure **messages-per-operation** and **median/p95 latency**,
and there's a real tradeoff between them:

- **Naive all-to-all** (every node forwards every new value directly to
  every other node) minimizes latency — one hop to everywhere — but message
  volume grows with `O(n)` per broadcast per node, so `O(n^2)` cluster-wide
  per value. That gets expensive fast as node count grows.
- **A sparser topology** (a tree, a grid, or a fixed low-fanout structure
  built from the given topology or a self-computed one) cuts total message
  volume substantially, at the cost of added latency — a value now takes
  multiple hops to reach a far node instead of one, and if it's a strict
  tree, a single dropped link before retries kick in can (temporarily)
  partition part of the cluster from a new value until the retry succeeds.
- **Batching** — instead of forwarding each `broadcast` value in its own
  message the instant it arrives, accumulate values for a short fixed
  window (tens of milliseconds) and forward them as a single batched
  message per neighbor — trades a small, bounded amount of added latency
  per value for a large cut in message count, since one network message
  now carries many values instead of one. This is usually the single
  biggest lever on the messages-per-operation score, independent of which
  topology is chosen.

The right choice among these is a genuine judgment call shaped by what's
being optimized for (the challenge's scoring explicitly rewards both low
latency *and* low message count, which pull in opposite directions) — worth
deciding deliberately rather than defaulting to whichever is simplest to
code first.

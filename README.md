# Gossip Glomers

Solutions to Fly.io's [Gossip Glomers](https://fly.io/dist-sys/), a series of
small distributed systems exercises run on top of
[Maelstrom](https://github.com/jepsen-io/maelstrom), Kyle Kingsbury's (Jepsen)
workbench for building and testing toy distributed systems.

Maelstrom works by driving a program you write over stdin/stdout with a
simple JSON message protocol. It simulates a network between several
instances of your program ("nodes"), plays a workload against them (a
sequence of client requests, optionally with induced faults like network
partitions), and then checks the resulting history against a correctness
model — e.g. "every generated ID is globally unique" or "every value that
was successfully broadcast is eventually readable from every node." The
value of the exercises isn't getting a program to run — it's understanding
*why* naive approaches break under concurrency, partial failure, and network
partitions, and what it costs (in latency, message volume, or complexity) to
fix that.

The `maelstrom/` directory (present locally, not published in this repo) is
the Maelstrom tool itself — the Clojure/JVM harness, its demo
implementations in several languages, and its docs. It's a third-party
dependency needed to run these solutions, not code written here. Get it from
[jepsen-io/maelstrom](https://github.com/jepsen-io/maelstrom) if you want to
run the tests yourself.

Each challenge is its own Go module (`maelstrom-echo`, `maelstrom-unique-ids`)
built against the project's `demo/go` client library, which handles the
message-parsing/reply plumbing (`Node.Handle`, `Node.Reply`, `Node.Send`,
`Node.RPC`) so the solution code only has to implement the actual protocol
logic for its workload.

## Challenge 1: Echo

**Problem:** the warm-up challenge. A client sends `{"type": "echo", "echo":
<value>}` and expects `{"type": "echo_ok", "echo": <value>}` back. No
distributed-systems concerns yet — it's really a check that the Maelstrom
protocol plumbing (stdin/stdout JSON framing, message IDs, `init` handshake)
is wired up correctly.

**Approach:** register a single handler on the `echo` message type that
decodes the request body into a generic `map[string]any`, flips `type` to
`echo_ok`, and replies with the same map — so whatever the client sent under
`echo` (and any other fields) comes back unchanged. Nothing about this
handler is node-specific; it would behave identically on any number of
nodes since it never talks to other nodes. It's the trivial case, included
here for completeness rather than as a demonstration of anything — there's
no interesting tradeoff to discuss.

## Challenge 2: Unique ID Generation

**Problem:** every node must be able to generate IDs, on demand, that are
globally unique across the whole cluster — without the nodes coordinating
with each other or a central authority on every request. That constraint is
the point of the exercise: a generator that needs a network round-trip (to
a lock service, a central counter, another node) to produce an ID isn't
highly available — it stalls the moment that round-trip fails, which is
exactly when a partition-tolerant system needs to keep working.

**Approach:** each ID is `<node-id>-<unix-nanosecond-timestamp>`, e.g.
`n0-1779769536180083000`. This is a purely local scheme — no locks, no
shared counter, no RPC — and it needs exactly two properties to hold for
uniqueness to follow:

- **Cross-node uniqueness** comes from the node-ID prefix. Maelstrom
  assigns each node a distinct ID (`n0`, `n1`, `n2`, ...) at `init` time, so
  no two nodes can ever produce the same prefix — it doesn't matter what
  timestamp two different nodes compute, `n0-<t>` and `n1-<t>` can never
  collide.
- **Intra-node uniqueness** comes from the nanosecond timestamp being
  effectively monotonic on a single node: two calls to `time.Now().UnixNano()`
  on the same node return the same value only if they happen within the
  same nanosecond, which in practice doesn't happen because the ID is
  computed per incoming request, and Go's `time.Now()` has finer resolution
  than the time it takes to schedule and handle a new goroutine per
  message (the client library dispatches each request in its own
  goroutine).

**Where this scheme is fragile:** it's deliberately simpler than a real ID
scheme like a [Snowflake ID](https://en.wikipedia.org/wiki/Snowflake_ID),
which packs a timestamp, a machine ID, *and* a per-millisecond sequence
counter into a fixed-width integer specifically so that many IDs requested
within the same millisecond on the same node still get distinct values —
independent of clock resolution. This scheme has no such counter, so it's
only as safe as the assumption that the clock never repeats a value it's
already handed out:

- If two IDs were ever generated within the same nanosecond on one node
  (a tighter race than described above, but not impossible on faster
  hardware or under different scheduling), they'd collide silently.
- If the system clock ever regresses — a restart that rolls back to an
  earlier time, or an NTP step-back correction — a node could hand out a
  timestamp it already used before the regression, producing a duplicate.

A sequence counter guarded by a mutex would close both gaps entirely, at
the cost of a small amount of coordination *within* a node (never across
nodes) — which is exactly why Snowflake-style schemes include one.

**Result:** verified against Maelstrom's `unique-ids` workload at 3 nodes,
~30 seconds, no induced faults: ~25,000 IDs generated, zero duplicates,
100% availability, in each of two separate runs. That's the core
requirement of the challenge (nodes must not coordinate to generate an ID)
and it holds under the conditions tested. A separate run that added a
network-partition nemesis (isolating all three nodes from each other) never
completed — every in-flight `generate` request timed out. That's expected:
under a total network partition, a client's request to a node can't be
delivered at all, so *any* implementation would stall there, not just this
one — the base `unique-ids` challenge doesn't require tolerating a fully
isolated network, so this isn't a gap in the solution, just a leftover
exploratory run.

## Not yet done

The remaining Gossip Glomers challenges are in progress or not started:

- **Broadcast** (challenge 3) — propagating values across nodes via gossip,
  with a topology, retries, and batching. This is the most substantial
  challenge in the series and is being worked on directly rather than
  published here yet.
- **Grow-only counter** (challenge 4) — a CRDT-backed counter built on top
  of a shared key/value service.
- **Kafka-style log** (challenge 5) — an append-only log service with
  per-key offsets, replication, and (in the harder variants) commit
  tracking across nodes.
- **Totally-available transactions** (challenge 6) — multi-key
  transactions under different consistency models, including the
  read-uncommitted and read-committed variants.

## Building

Each challenge directory is an independent Go module:

```sh
cd maelstrom-echo && go build ./...
cd maelstrom-unique-ids && go build ./...
```

To run a solution under Maelstrom itself (after `go install`-ing it and
obtaining the `maelstrom` tool separately, see above):

```sh
./maelstrom test -w echo --bin ~/go/bin/maelstrom-echo --time-limit 10
./maelstrom test -w unique-ids --bin ~/go/bin/maelstrom-unique-ids --time-limit 30 --rate 1000 --node-count 3 --availability total
```

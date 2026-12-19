# Go memory and GC optimization: one compact field guide

This guide merges eight Chinese articles: GC principles and production tuning, object layout, escape analysis, zero-allocation work, buffer reuse, backend tips, retention traps, and GC metrics. The WeChat originals are behind an environment-verification wall; only the Tencent News mirror was readable. Every command and API below was checked against the official Go docs.

**Rule zero: measure first.** Change one thing at a time and re-run the same benchmark.

```bash
go test -bench=. -benchmem -count=5 ./...          # ns/op, B/op, allocs/op
go build -gcflags='-m=2' ./...                     # stack vs heap decisions
go tool pprof -http=:8080 http://localhost:6060/debug/pprof/heap
```

## 1. The mental model

A **stack** belongs to one goroutine. A pointer move frees its values; no collector is involved. A **heap** object is shared and reclaimed by the garbage collector (GC). Escape analysis is the compiler pass that decides which one you get.

Go's GC is concurrent tri-color mark-sweep. **White** means not reached, **grey** means queued for scanning, **black** means scanned. A write barrier preserves those colors while the application keeps writing pointers. There are two short stop-the-world (STW) pauses: mark setup and mark termination. The collector is non-generational by default.

Escape triggers to look for in `-m=2` output (`escapes to heap`, `moved to heap: x`, `leaking param`): returning a pointer to a local, sending that pointer on a channel, storing it in a global/map/slice, capturing a variable in a closure that outlives the call, and boxing a value into an `interface{}`. Taking `&x` or calling `new(T)` for purely local use does **not** escape. Use `-m -m` to see the reason (`leaking param: x to result ~r0`) and `go build -gcflags='-S' ./... | grep -E 'newobject|mallocgc'` to confirm a real heap allocation.

- Pass small structs **by value**; use pointers for large ones. Copying a large struct on every call costs more than a heap allocation.
- Pass values into goroutines instead of capturing them: `go func(v int){ ... }(n)`.
- Prefer `[]T` over `[]*T` when elements are small. `[]T` stores values inline: one allocation and no extra pointers for the GC to scan. `[]*T` allocates each element and adds one pointer per element.
- Go 1.17 shipped the register ABI; SSA arrived in Go 1.7, not 1.17. Escape and benchmark results change with inlining and compiler version, so check with the compiler you actually ship.

## 2. Remove allocations

```go
vals := make([]int, 0, n)          // one allocation instead of repeated growth
m := make(map[string]int, n)

var b strings.Builder
b.Grow(totalLen)                   // one allocation, no geometric regrowth
for _, s := range parts { b.WriteString(s) }
out := b.String()                  // never copy a Builder after first write

buf := make([]byte, 0, 64)
buf = strconv.AppendInt(buf, n, 10) // append-style API, no fmt.Sprintf allocation
```

Reuse temporary objects with `sync.Pool`. `Get` may return dirty data and the GC may drop pooled items at any cycle — the pool is not a cache.

```go
var pool = sync.Pool{New: func() any { return new(bytes.Buffer) }}
b := pool.Get().(*bytes.Buffer)
b.Reset()
defer func() { b.Reset(); pool.Put(b) }()
```

Drop oversized buffers before `Put` (`if b.Cap() > 64<<10 { return }`) so one large request does not pin peak memory forever. Never hold a pointer into a pooled buffer after `Put`.

For zero-allocation hot paths, assert the number instead of trusting the compiler:

```go
if n := testing.AllocsPerRun(100, func() { f() }); n != 0 { t.Fatalf("allocs = %v", n) }
```

Assign results to a package-level `sink` (or call `runtime.KeepAlive`) in benchmarks. Otherwise the compiler can remove the work and report a fake zero.

## 3. Shrink structs

Go lays out fields in declaration order and inserts padding to align each field. It does not reorder them for you. On a 64-bit machine, `bool` is 1 byte, `int32` is 4, and `int64` or a pointer is 8.

```go
type Bad  struct { a bool; b int64; c bool }       // Sizeof == 24
type Good struct { b int64; a, c bool }            // Sizeof == 16
```

Put the largest fields first. The published 72 B → 64 B case is the same trick on a bigger struct. Check with `unsafe.Sizeof`, `unsafe.Alignof`, `unsafe.Offsetof`, or `fieldalignment` (`go install golang.org/x/tools/go/analysis/passes/fieldalignment/cmd/fieldalignment@latest`).

`unsafe.Sizeof` counts only the header: a slice is 24 bytes (pointer, len, cap) and an interface is 16, excluding what they point to.

## 4. Stop retaining memory

- `small := big[:10]` keeps the **whole** backing array alive. To release it, copy: `small := slices.Clone(big[:10])` (Go 1.21+) or `append([]T(nil), big[:10]...)`.
- `s := big[:10:10]` and `slices.Clip(s)` only clamp `cap`, so `append` cannot write into the old array. They do **not** release the array.
- `s = s[:0]` keeps peak capacity and old element pointers. Clear the unused slots (`clear(s[k:])`, Go 1.21+) or drop the slice.
- `append` growth allocates a new array and copies; a slice can hold roughly 1.25–2x its length in memory. Preallocate when the size is known.
- `delete` on a map does not shrink its buckets. Recreate the map to release memory.
- `unsafe.String(unsafe.SliceData(b), len(b))` (Go 1.20+) avoids a copy but shares the byte slice. Never mutate `b` afterwards, and never do this with pooled buffers.

## 5. Caches for large data sets

For a gigabyte-scale `[]byte` cache, a library such as `bigcache` keeps the pointer count low, so the GC has little to scan. The trade-off is manual encode/decode and a bounded lifetime. Unbounded retention and slow cleanup cause OOM restarts; cap the TTL and the total size.

## 6. Tune the GC last

`GOGC` sets the trigger: the next cycle starts at `live heap × (1 + GOGC/100)`. Default `GOGC=100` means the heap may double. Raising it to `200` cuts GC CPU at the cost of memory; lowering it does the reverse.

`GOMEMLIMIT` (Go 1.19+) is a **soft** memory limit. The GC works harder as total memory approaches it; it cannot stop an OOM caused by a leak or non-Go memory. In a container, set it below the memory limit. `GOGC=off` with `GOMEMLIMIT` set collects only near the limit — use it deliberately, since `GOGC=off` alone grows until OOM.

```bash
GODEBUG=gctrace=1 ./app             # per-cycle heap size and pause
go tool pprof -sample_index=alloc_space mem.out   # where allocations happen
go tool pprof -sample_index=inuse_space mem.out   # what is still retained
```

Use the right memory counters. In `runtime.MemStats`, `Alloc`/`HeapAlloc`, `HeapSys`, `NextGC`, and `HeapObjects` are snapshots; `TotalAlloc`, `Mallocs`, `Frees`, `NumGC`, and `PauseTotalNs` are cumulative since start. Take the difference between two reads. `ReadMemStats` briefly stops the world, so sample at a modest interval or use `runtime/metrics`.

Do not report average GC pause: one 30 ms pause in 1000 cycles disappears in the mean. `PauseNs` is a ring buffer of the last 256 pauses; sort the samples and report p99 and max. `GODEBUG=gctrace=1` and `go tool trace` show the long tail directly.

## Work order

1. Benchmark with `-benchmem` and collect a heap profile.
2. Remove allocations: preallocate, use values, `Builder`, `sync.Pool`.
3. Order struct fields and cut retention (`Clone`, `clear`, bounded caches).
4. Confirm with `-m=2` and a new profile.
5. Only then adjust `GOGC` / `GOMEMLIMIT`.

Optimize measured hot paths. A "zero allocations" benchmark is not worth unreadable code.

# Benchmark with generated seeds

This opt-in benchmark measures a Foliolet binary with synthetic seeds of 100,
1,000, and 10,000 entries. CI does not run it with these sizes and checks no
timing. A small Go test only keeps the command working.

From the repository root, build the binary with the release settings and run the
benchmark on an otherwise idle machine.

```sh
CGO_ENABLED=0 go build -trimpath -buildvcs=false -o foliolet ./cmd/foliolet
go run ./test/benchmark > report.md
```

The report is Markdown on stdout, and progress goes to stderr. Run
`go run ./test/benchmark -help` for all options. For example,
`-sizes 100,1000 -samples 20 -starts 3` gives a quick impression.

## Seeds

The generator is deterministic. The same entry count produces the same bytes on
every platform, and the report lists their SHA-256 digests. Seeds are written
to a temporary directory and removed afterwards. Pass `-seeds <directory>`
outside the repository to keep them, for example to profile `foliolet serve`.

One in ten entries is an author, and the others are articles. Every article
links to an author, an image, and three other articles. There is one image for
every ten entries in addition to the entry count. Titles and texts are in
`en-US`, and two thirds also have a `ja` translation. About 5% of the articles
are drafts, and another 5% have unpublished changes.

## Measurements

Every worker has its own process, in-memory database, port, and Webhook
receiver on loopback. The benchmark runs all sizes with one worker and then
with four, which `-workers` changes. All workers run the same phase at the same
time and wait for each other between phases.

| Measurement | Content |
| --- | --- |
| Start to readiness | From starting the process to its `FOLIOLET_ADDR` line |
| Reset | `POST /__foliolet/reset` after the publications |
| Read by ID | A published article |
| Filtered page | 20 articles of one category in `ja`, newest first, without includes. A category holds about 9% of the entries |
| Linked entries | One article selected by `sys.id` with `include=2` |
| Publish through event enqueue | The publish request for an edited article with one matching subscription. Its response follows the commit of the entry and the event |
| Publish to receiver arrival | From sending the same request to the arrival of the event at the receiver |
| Idle RSS | One second after readiness |
| Peak RSS | Highest RSS since the start of the process, at readiness and after all operations |

The receiver holds each request until the publish response has arrived, and the
next edit waits for the delivery to finish. Receiver processing therefore never
counts as publication time. Edits are not timed.

Latencies include the loopback connection and reading the whole response in the
client, which runs on the same machine. They are nearest-rank percentiles over
the samples of all workers. With one worker and ten starts, p95 equals the
maximum. Seeds are in the page cache. Memory is the sum for all workers and
counts shared binary pages once for each process. It is available on Linux only.

The benchmark checks the contents of every response. Workers publish different
titles for the same entries and then read them back, so it fails if they share
state or receive events from each other.

## First baseline

Measured on 2026-12-26 with the server code of commit `813410e`, the default
options, and the build command above, in a virtual machine with 15 GiB of
memory and Linux 6.18. The run took 2 minutes and 40 seconds. Compare results
only between runs on the same machine with the same seed digests.

- Platform: linux/amd64, 4 logical CPUs, Intel(R) Xeon(R) Processor @ 2.10GHz
- Binary: 17.2 MiB, go1.27.5, -trimpath=true CGO_ENABLED=0 GOARCH=amd64 GOOS=linux GOAMD64=v1
- Samples per worker: 10 starts and resets, 100 requests of each kind after 10 warm-up requests
- Seed with 100 entries: SHA-256 `26c45774e01658450b0d22bfe8a16029178d70aab4520468194da76bf802defe`
- Seed with 1000 entries: SHA-256 `b4f39c52c4cb9d1c6364773d91aa4a5fdcd3bf58e94f4c6e81aad84ddd3982cb`
- Seed with 10000 entries: SHA-256 `967e574969090a86b217865aa553ea7e0438f910003764d963bb70f0742962bb`

### Workers: 1

| p50 / p95 / max in ms | 100 entries | 1000 entries | 10000 entries |
| --- | --- | --- | --- |
| Start to readiness | 25.44 / 28.46 / 28.46 | 160.03 / 196.60 / 196.60 | 1520.07 / 1587.20 / 1587.20 |
| Reset | 14.76 / 15.92 / 15.92 | 146.76 / 190.03 / 190.03 | 1338.43 / 1988.34 / 1988.34 |
| Read by ID | 0.48 / 0.64 / 1.05 | 0.40 / 0.65 / 1.21 | 0.53 / 0.68 / 0.80 |
| Filtered page | 3.66 / 4.53 / 4.80 | 26.42 / 34.32 / 36.18 | 230.46 / 334.20 / 409.93 |
| Linked entries | 1.52 / 2.82 / 3.63 | 1.95 / 2.94 / 3.84 | 2.12 / 2.84 / 3.55 |
| Publish through event enqueue | 0.80 / 1.07 / 1.65 | 0.83 / 1.08 / 1.51 | 0.87 / 1.21 / 6.23 |
| Publish to receiver arrival | 0.94 / 1.32 / 1.88 | 0.95 / 1.31 / 1.65 | 1.01 / 1.33 / 6.22 |

| Total RSS | | | |
| --- | --- | --- | --- |
| Idle | 19.0 MiB | 61.1 MiB | 513.8 MiB |
| Peak at readiness | 19.0 MiB | 61.1 MiB | 513.8 MiB |
| Peak after all operations | 25.6 MiB | 89.2 MiB | 695.4 MiB |

### Workers: 4

| p50 / p95 / max in ms | 100 entries | 1000 entries | 10000 entries |
| --- | --- | --- | --- |
| Start to readiness | 37.69 / 46.61 / 48.57 | 224.59 / 272.51 / 285.37 | 1967.66 / 2377.70 / 2446.40 |
| Reset | 24.75 / 35.06 / 39.44 | 177.74 / 240.55 / 256.86 | 1511.18 / 1636.78 / 1676.49 |
| Read by ID | 0.54 / 1.36 / 2.58 | 0.48 / 1.08 / 3.10 | 0.59 / 1.30 / 2.24 |
| Filtered page | 6.10 / 11.99 / 17.64 | 31.87 / 46.92 / 58.70 | 293.67 / 377.89 / 507.45 |
| Linked entries | 2.62 / 5.62 / 13.38 | 2.19 / 5.48 / 12.44 | 2.14 / 4.57 / 12.68 |
| Publish through event enqueue | 0.86 / 1.45 / 6.70 | 0.82 / 1.58 / 2.50 | 0.69 / 1.12 / 2.15 |
| Publish to receiver arrival | 0.96 / 1.56 / 6.77 | 0.93 / 1.72 / 2.94 | 0.77 / 1.23 / 1.94 |

| Total RSS | | | |
| --- | --- | --- | --- |
| Idle | 83.1 MiB | 300.6 MiB | 2273.3 MiB |
| Peak at readiness | 83.1 MiB | 300.6 MiB | 2273.3 MiB |
| Peak after all operations | 118.4 MiB | 428.2 MiB | 2912.2 MiB |

## Without the seed digest

Since #54, only `--database` computes the seed digest. This comparison ran the
server code of commit `5151e0b` and then the change on the same machine, on
2026-12-26 with the build command above and
`-sizes 10000 -samples 10 -warmup 2 -starts 5`. The platform, the Go version,
and the seed are those of the first baseline.

| 10,000 entries | 1 worker before | 1 worker after | 4 workers before | 4 workers after |
| --- | --- | --- | --- | --- |
| Start to readiness, p50 / p95 in ms | 1745.79 / 1820.44 | 749.03 / 821.57 | 2077.61 / 2218.60 | 848.56 / 912.23 |
| Reset, p50 / p95 in ms | 1481.02 / 1536.47 | 578.43 / 606.56 | 1701.70 / 1953.03 | 620.20 / 715.45 |
| Peak RSS at readiness | 598.8 MiB | 279.3 MiB | 2429.8 MiB | 1237.8 MiB |
| Peak RSS after all operations | 721.7 MiB | 518.6 MiB | 2893.7 MiB | 1881.1 MiB |

## Without decoding every entry

Since #91, a collection query reads only the values that it filters or sorts by,
and decodes the published snapshots of the returned page. This comparison ran
the server code of commit `8b42fe7` and then the change on the same machine, on
2026-12-26 with the build command above and
`-sizes 1000,10000 -starts 2`. The platform, the Go version, and the seeds are
those of the first baseline.

| p50 / p95 in ms, 1 worker | 1000 before | 1000 after | 10000 before | 10000 after |
| --- | --- | --- | --- | --- |
| Filtered page | 35.68 / 40.21 | 9.65 / 12.68 | 309.84 / 373.73 | 76.48 / 88.41 |
| Read by ID | 0.65 / 0.93 | 0.57 / 0.68 | 0.51 / 0.72 | 0.64 / 0.75 |
| Linked entries | 2.35 / 3.04 | 2.25 / 3.36 | 2.47 / 3.08 | 1.89 / 2.84 |
| Publish through event enqueue | 0.99 / 1.25 | 0.99 / 1.33 | 1.04 / 1.35 | 1.02 / 1.26 |
| Peak RSS after all operations | 59.0 MiB | 55.0 MiB | 489.2 MiB | 373.1 MiB |

| p50 / p95 in ms, 4 workers | 1000 before | 1000 after | 10000 before | 10000 after |
| --- | --- | --- | --- | --- |
| Filtered page | 40.78 / 60.25 | 9.06 / 15.77 | 363.94 / 465.52 | 56.93 / 86.62 |
| Read by ID | 0.71 / 1.79 | 0.54 / 1.22 | 0.67 / 1.95 | 0.56 / 1.34 |
| Linked entries | 2.47 / 6.25 | 2.98 / 7.37 | 3.10 / 7.26 | 2.68 / 5.91 |
| Publish through event enqueue | 0.92 / 1.75 | 0.98 / 1.80 | 0.98 / 1.55 | 0.94 / 1.60 |
| Peak RSS after all operations | 297.0 MiB | 225.4 MiB | 1777.9 MiB | 1497.1 MiB |

In a Go benchmark of the filtered page with 10,000 entries, one request
allocated 159 MB in 1,030,000 objects before and 0.8 MB in 15,000 objects after.
Most of the remaining time is SQLite parsing the snapshots of the content type.

## Priorities

Four processes with 1,000 entries each become ready in under 0.3 seconds and
together peak below 430 MiB. That is practical on a small CI runner. With
10,000 entries each, startup took about 2 seconds and the processes needed
almost 3 GiB. Without the seed digest they take under 1 second and 2 GiB, so
shared runners need fewer workers or smaller seeds.

Go benchmarks of the individual steps with the 10,000-entry seed suggest this
order for changes.

1. Seed loading. Computing the seed digest took about 0.75 of the 1.1 seconds
   needed to fill the database and caused almost 80% of its allocations. Only
   `--database` still computes it.
2. Unindexed collection reads. A filtered page read and decoded every entry,
   including its draft, which took about 0.2 of its 0.23 seconds. It now decodes
   only the returned page, but SQLite still visits every entry.
3. Reads by ID, linked entries, and publication do not slow down as the seed
   grows and need no change.

One baseline from a virtual machine does not justify thresholds in CI.

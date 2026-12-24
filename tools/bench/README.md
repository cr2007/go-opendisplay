# Benchmark tools

## p95 of one upload

`odbench e2e` does one upload and prints one JSON line.
It prints the line also when the upload fails or exceeds its time limit (`-timeout`, default 3m).

Times are in ms. `start` is in UTC.

| Phase | From and to |
|-------|-------------|
| `find` | The scan until the display answers. |
| `open` | Connect, discovery, session and config read. |
| `prepare` | Dither and compress on the host. |
| `upload` | The START frame to the last progress call (data out). |
| `refresh` | Data out to the refresh reply. It holds the last ACK, END and the panel refresh. |
| `close` | The disconnect. |

If all data fits in the START frame, there is no progress call. Then the line has no `upload`, and `refresh` starts at the START frame.
A failed run has `error` and `failed_in`, and no time for that phase or for later phases.
The harness calls the library. It does not include the start of the CLI process.

### Procedure

Do not run it on the real display without an OK from the agent that uses the display.

1. Build one binary for each version. For a version without `e2e`, copy `tools/bench/odbench` into its worktree first.
   `go build -o /tmp/odbench-a ./tools/bench/odbench`
2. Run the series in A B B A order. The script takes the device lock
   (`flock /run/user/$UID/opendisplay-device.lock`) and keeps it until the end. Do not add a second `flock`.
   `OPENDISPLAY_DEVICE=... tools/bench/run_p95.sh /tmp/odbench-a /tmp/odbench-b 100 >bench-results/p95.jsonl`
3. Make the report.
   `uv run --no-project --with numpy --with scipy tools/bench/summarize.py p95 bench-results/p95.jsonl`

A stable p95 needs 59 runs or more for each version (30 blocks). Use 200 runs (100 blocks) when you can.

Do not remove failed or slow runs. The report counts a failed run as the slowest,
so that a stalled run does not make p95 look better (coordinated omission).

Mask addresses in all output that you keep or send. `odbench e2e` shows the address and the name as `<display>`.
Never put the value of `OPENDISPLAY_DEVICE` in a file, a commit or a report.

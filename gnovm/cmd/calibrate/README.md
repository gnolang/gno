# Gas Calibration Benchmarks

Tools and data for calibrating GnoVM's allocation gas model (`allocGasTable` in `alloc.go`).

## Model

The allocation gas model uses:

- **6 exact table entries** (1B–32B): directly from benchmark medians, covering Go's tiny/small allocator tier where costs are flat-ish.
- **Power-law fit** (64B+): `ns = C × size^α`, a straight line in log-log space. The power-law captures the sublinear growth due to Go's `memclr` zero-fill dominating large allocation cost.

At runtime, `allocGas()` uses a 32-entry lookup table indexed by `bits.Len64(size)` with linear interpolation between entries — O(1), ~1.5ns.

## Benchmark Machine

The reference benchmarks (`bench_output_do_dedicated.txt`) were run on:

- **Provider**: DigitalOcean Dedicated Droplet
- **OS**: Linux (goos: linux)
- **Arch**: amd64 (goarch: amd64)
- **CPU**: Intel Xeon Platinum 8168 @ 2.70GHz, 2 cores
- **Go**: 1.24
- **Flags**: `-bench=BenchmarkAlloc -benchmem -count=5 -timeout=30m`
- **Date**: 2026-03-14

Power-law fit result: `ns = 0.47 × size^0.925` (α = 0.925).

Gas unit: 1 gas = 1 nanosecond of wall time on the reference hardware.

## Usage

### 1. Run benchmarks on target hardware

```bash
cd gnovm/cmd/calibrate
go test -bench=BenchmarkAlloc -benchmem -count=5 -timeout=30m . > bench_output.txt
```

### 2. Generate table

```bash
python3 gen_alloc_table.py bench_output.txt --cpu-base-ns 1.0
```

This prints:
- The power-law fit parameters (C, α)
- A Go `allocGasTable` declaration (in milligas — divide by 1000 for gas units)
- An accuracy report (actual vs model for every benchmark size)
- A plot (`alloc_gas_model.png`)

### 4. Update alloc.go

Convert the printed milligas table to gas (divide by 1000) and replace the `allocGasTable` in `gnovm/pkg/gnolang/alloc.go`.

## Files

| File | Description |
|------|-------------|
| `alloc_bench_test.go` | Go benchmarks: `make([]byte, N)` for N = 1B to 1GB |
| `gen_alloc_table.py` | Parses benchmark output, fits model, generates table + plot |
| `bench_output_do_dedicated.txt` | Reference benchmark data (DO Dedicated, amd64, Go 1.24) |
| `bench_output_do_amd64.txt` | Older data from DO Regular (shared vCPU), kept for comparison |

## Op handler constants (`OpCPU*` in `machine.go`)

`op_bench_analysis.txt` is produced from a reference-box run of the op
benchmarks and compares each fit to the current constant:

```bash
go test -run='^$' -bench='BenchmarkOp' -benchtime=2s -count=3 -timeout=60m ./pkg/gnolang/ | tee cmd/calibrate/op_bench_do_dedicated.txt
python3 cmd/calibrate/gen_analysis.py cmd/calibrate/op_bench_do_dedicated.txt pkg/gnolang/machine.go > cmd/calibrate/op_bench_analysis.txt
```

On other hardware pass a third argument, measured-ns per reference-ns, taken as
1 ÷ (table ÷ `ns/op(pure)`) over several flat ops marked `ok`; a tight spread
across ops is what makes the factor trustworthy. `embedwalk_bench_m5_arm64.txt`
is such a dev-box run (factor 2.1 → `0.476`) behind the `OpCPUSlopeEmbed*`
constants; SECTION 2b of the report reads their three slopes from
`BenchmarkOpEmbedWalk`. `closurescan_bench_m5_arm64.txt` is the same kind of
run behind `OpCPUSlopePreprocessClosureScan`; its header gives the rule that
turns `BenchmarkFindFirstClosure` ns/frame into the slope.
`readonlystep_bench_m5_arm64.txt` calibrates `OpCPUSlopeReadonlyStep` from the worst buildable in-memory layout.
`closurecapture_bench_7840u_amd64.txt` does the same for
`OpCPUSlopePreprocessCaptureGrowCopy` from `BenchmarkGrowBlockValues`, and
for `OpCPUSlopePreprocessClosureCapture` from `BenchmarkClosureCapture`.

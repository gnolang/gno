# Groups swap.sh PROBE lines by swap steps: mean gas, library share, gas per library call.
import re, sys, statistics as st
B = [(1, 1, "1"), (2, 2, "2"), (3, 10, "3-10"), (11, 50, "11-50"), (51, 10**9, "51+")]
rows = {}
for l in open(sys.argv[1]):
    m = re.match(r"PROBE swap gas=(\d+) libgas=(\d+) libcalls=(\d+) steps=(\d+)", l)
    if not m: continue
    g, lg, lc, s = map(int, m.groups())
    for lo, hi, name in B:
        if lo <= s <= hi: rows.setdefault(name, []).append((g, lg, lc, s))
for lo, hi, name in B:
    r = rows.get(name)
    if not r: continue
    g = st.mean(x[0] for x in r); gm = st.median(x[0] for x in r)
    sh = sum(x[1] for x in r) / sum(x[0] for x in r)
    per = sum(x[1] for x in r) / sum(x[2] for x in r)
    print(f"{name:6s} steps={min(x[3] for x in r)}-{max(x[3] for x in r)} swaps={len(r):4d} mean={g/1e6:9.1f}M median={gm/1e6:9.1f}M libshare={sh:.0%} gas/libcall={per/1e3:.0f}k")

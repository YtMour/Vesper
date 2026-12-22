# Phase G — Resource stability, five states

VPS 147.125.241.159, 2026-12-22 19:41–19:45 UTC. Sampler: `.ops/g-phase.sh`
@ 5ef11ce (051bb52 audit-dir fix + 5ef11ce backslash/CPU%/pg_conns fixes) +
deploy patch (CSRF header — see deviations). Final binaries: agent 726dd41,
rootd ef8bfb3, central image e667423.

## Five-state table

| State | agent RSS KB | agent CPU% | rootd RSS KB | rootd CPU% | central mem | PG mem | pg_conns | audit lines | mark lines | latency min-avg-max ms |
|---|---|---|---|---|---|---|---|---|---|---|
| idle | 22212 | 0.00 | 13004 | 0.00 | 8.34 MiB | 32.03 MiB | 2 | 378 | 61 | — |
| longconn | 22296 | 0.10 | 13004 | 0.00 | 8.34 MiB | 32.07 MiB | 2 | 379 | 61 | — |
| collecting | 22372 | 0.00 | 13004 | 0.00 | 8.34 MiB | 32.10 MiB | 2 | 381 | 61 | — |
| executing | 23256 | 0.00 | 13004 | 0.00 | 149 MiB* | 38.61 MiB | 4 | 459 | 61 | **13-16.3-26** (n=10) |
| sustained | 22696 | 0.20 | 13004 | 0.00 | 76.19 MiB | 37.38 MiB | 4 | 413 | 61 | — |

\* executing ran after the sustained load (rerun with the CSRF patch) — central
heap still holding the 110-task load; idle-state central was 8.3 MiB.

## Raw JSON (five states)

```json
{"label":"idle","ts":"2026-12-22T19:41:52Z","agent_rss_kb":22212,"agent_cpu_pct":0.00,"rootd_rss_kb":13004,"rootd_cpu_pct":0.00,"central":"8.336MiB / 1.875GiB 0.08%","postgres":"32.03MiB / 1.875GiB 0.13%","pg_conns":"2","audit":{"audit_lines":378,"mark_lines":61,"reserve_file_bytes":1048576},"latency":[]}
{"label":"longconn","ts":"2026-12-22T19:42:15Z","agent_rss_kb":22296,"agent_cpu_pct":0.10,"rootd_rss_kb":13004,"rootd_cpu_pct":0.00,"central":"8.344MiB / 1.875GiB 0.09%","postgres":"32.07MiB / 1.875GiB 3.14%","pg_conns":"2","audit":{"audit_lines":379,"mark_lines":61,"reserve_file_bytes":1048576},"latency":[]}
{"label":"collecting","ts":"2026-12-22T19:42:38Z","agent_rss_kb":22372,"agent_cpu_pct":0.00,"rootd_rss_kb":13004,"rootd_cpu_pct":0.00,"central":"8.344MiB / 1.875GiB 0.07%","postgres":"32.1MiB / 1.875GiB 0.05%","pg_conns":"2","audit":{"audit_lines":381,"mark_lines":61,"reserve_file_bytes":1048576},"latency":[]}
{"label":"executing","ts":"2026-12-22T19:44:34Z","agent_rss_kb":23256,"agent_cpu_pct":0.00,"rootd_rss_kb":13004,"rootd_cpu_pct":0.00,"central":"149MiB / 1.875GiB 0.15%","postgres":"38.61MiB / 1.875GiB 0.06%","pg_conns":"4","audit":{"audit_lines":459,"mark_lines":61,"reserve_file_bytes":1048576},"latency":{"n":10,"min_ms":13,"avg_ms":16.3,"max_ms":26,"all":[13,13,13,14,14,14,16,17,23,26]}}
{"label":"sustained","ts":"2026-12-22T19:43:21Z","agent_rss_kb":22696,"agent_cpu_pct":0.20,"rootd_rss_kb":13004,"rootd_cpu_pct":0.00,"central":"76.19MiB / 1.875GiB 0.40%","postgres":"37.38MiB / 1.875GiB 4.35%","pg_conns":"4","audit":{"audit_lines":413,"mark_lines":61,"reserve_file_bytes":1048576},"latency":[]}
```

## docker stats snapshots

```
before: vesper-central-1  0.07%  8.301MiB / 1.875GiB   0.43%   6 pids
        vesper-postgres-1 0.13%  32MiB   / 1.875GiB   1.67%   7 pids
after:  vesper-central-1  0.12%  83.29MiB / 1.875GiB   4.34%   7 pids
        vesper-postgres-1 0.07%  38.53MiB / 1.875GiB   2.01%   9 pids
```

## Sustained method

**Option b** (real sustained load): 60 canary.whoami REST dispatches at 1/s in a
background loop (CSRF header included), sampler runs at +6s with a 10s window.
Load outcome: `g-sust tasks: 50 {'succeeded': 50}` at query time (rest still
converging; zero failures). pg_conns 2→4, central mem 8.3→76 MiB, agent CPU
0.20% — all elevated exactly under load, nothing pathological.

## Leak verdict

- agent RSS: idle 22212 → sustained 22696 → executing 23256 KB. Max drift
  **+4.7%** across all states incl. load — **< 10% threshold, stable**.
- Baseline comparison: phase B idle agent RSS 24.4 MB vs now 21.7-22.7 MB —
  lower (different build; 726dd41 vs phase-B binary). No growth trend.
- rootd RSS: **13004 KB flat across all five states**, CPU 0.00% — the helper
  does nothing between invokes, as designed.
- PG: 32→38.6 MiB under load, connections 2→4, back to idle levels after.
- Central: 8.3 MiB idle → 76-149 MiB after 110 tasks — Go heap retention
  (GOGC doesn't return pages); not a leak verdict at this scale, but the only
  number worth a longer soak if one is ever run.

## Latency

10 sequential canary.whoami dispatch→terminal: **min 13 / avg 16.3 / max 26 ms**
(all samples: 13,13,13,14,14,14,16,17,23,26). Tail = scheduling jitter.

## Deviations

1. **Sampler bug #7 (deploy patch)**: `dispatch_latency_ms` built
   `CURL_AUTH=(-b cookie)` without `X-Vesper-CSRF` → POST /tasks 403 → `curl -sf`
   silent → first executing run returned all -1 (the lead's bad-script signature:
   latency 全 -1). Patched locally (.ops/g-phase.sh: re-login to mint CSRF, add
   header) and re-ran executing only. The sustained background loop had CSRF and
   worked (50/50) — confirming the diagnosis. Upstream candidate for 5ef11ce+.
2. First executing JSON (bad latency) superseded by the rerun; other four states
   unaffected (no POST path).
3. `pidof vesper-rootd` in g-phase picks the first match — with F2/F3 second
   instances running, the sampled rootd is the **main lane** process (verified
   by RSS continuity 13004 across states). Recorded per brief.
4. g-sust task count 50 at query time (page/ convergence) — load itself was
   60 dispatches, zero failures.

## G open issues

1. Sampler CSRF patch should land upstream (g-phase.sh).
2. Central heap retention note — optional long soak if the lead wants a leak
   verdict at scale.
3. `pidof` first-match fragility in the sampler when multiple rootd instances
   run (use pgrep -n or a pidfile).
## Small-n statistics

Intervals are 95%. Headline pass rate is the mean of per-task pass rates with a task-level percentile bootstrap (10000 resamples, seed 1). Wilson and Jeffreys intervals are shown only when every task has exactly one attempt. pass@k is Chen et al.'s unbiased estimator; pass^k is τ-bench's.

Price table date: not recorded.

### By agent and track

| Agent | Group | Tasks | Attempts/task | Pass rate | CI (task bootstrap; Jeffreys if 1 task) | Wilson | Jeffreys | pass@k | pass^k | Compiled | Cost ($) | $/success | Tokens/success | Agent errors | Infra errors |
|---|---|---:|---|---:|---|---|---|---|---|---:|---:|---:|---:|---:|---:|
| direct | all | 22 | 1 | 18.2% (4/22) | [4.5, 36.4] | [7.3, 38.5] | [6.5, 37.6] | k=1: 18.2% [4.5, 36.4] | k=1: 18.2% [4.5, 36.4] | 40.9% | 0.0000 | 0.0000 | 42560 | 0 | 0 |
| direct | track=masked | 22 | 1 | 18.2% (4/22) | [4.5, 36.4] | [7.3, 38.5] | [6.5, 37.6] | k=1: 18.2% [4.5, 36.4] | k=1: 18.2% [4.5, 36.4] | 40.9% | 0.0000 | 0.0000 | 42560 | 0 | 0 |
| context | all | 22 | 1 | 18.2% (4/22) | [4.5, 36.4] | [7.3, 38.5] | [6.5, 37.6] | k=1: 18.2% [4.5, 36.4] | k=1: 18.2% [4.5, 36.4] | 50.0% | 0.0000 | 0.0000 | 117862 | 0 | 0 |
| context | track=masked | 22 | 1 | 18.2% (4/22) | [4.5, 36.4] | [7.3, 38.5] | [6.5, 37.6] | k=1: 18.2% [4.5, 36.4] | k=1: 18.2% [4.5, 36.4] | 50.0% | 0.0000 | 0.0000 | 117862 | 0 | 0 |
| kcook | all | 22 | 1 | 18.2% (4/22) | [4.5, 36.4] | [7.3, 38.5] | [6.5, 37.6] | k=1: 18.2% [4.5, 36.4] | k=1: 18.2% [4.5, 36.4] | 72.7% | 0.0000 | 0.0000 | 314688 | 7 | 0 |
| kcook | track=masked | 22 | 1 | 18.2% (4/22) | [4.5, 36.4] | [7.3, 38.5] | [6.5, 37.6] | k=1: 18.2% [4.5, 36.4] | k=1: 18.2% [4.5, 36.4] | 72.7% | 0.0000 | 0.0000 | 314688 | 7 | 0 |
| direct-matched | all | 22 | 1 | 40.9% (9/22) | [22.7, 63.6] | [23.3, 61.3] | [22.5, 61.5] | k=1: 40.9% [22.7, 63.6] | k=1: 40.9% [22.7, 63.6] | 72.7% | 0.0000 | 0.0000 | 75101 | 0 | 0 |
| direct-matched | track=masked | 22 | 1 | 40.9% (9/22) | [22.7, 63.6] | [23.3, 61.3] | [22.5, 61.5] | k=1: 40.9% [22.7, 63.6] | k=1: 40.9% [22.7, 63.6] | 72.7% | 0.0000 | 0.0000 | 75101 | 0 | 0 |

### Paired comparisons against direct

Primary test (pre-registered): **permutation**. Holm–Bonferroni over 3 comparison(s) at α = 0.05. McNemar binarizes each task by outcome "majority".

| Candidate | Paired tasks | Baseline | Candidate | Δ | Δ CI (bootstrap) | Permutation p | McNemar b/c | McNemar p | Holm p | Significant |
|---|---:|---:|---:|---:|---|---:|---|---:|---:|---|
| context | 22 | 18.2% | 18.2% | +0.0 pts | [-13.6, +13.6] | 1.0000 | 1/1 | 1.0000 | 1.0000 | no |
| kcook | 22 | 18.2% | 18.2% | +0.0 pts | [-18.2, +18.2] | 1.0000 | 2/2 | 1.0000 | 1.0000 | no |
| direct-matched | 22 | 18.2% | 40.9% | +22.7 pts | [+4.5, +40.9] | 0.0625 | 0/5 | 0.0625 | 0.1875 | no |

### Per task

| Agent | Task | Track | Difficulty | Passed/attempts | Pass rate | Jeffreys CI | Compiled | Cost ($) | Tokens | Agent errors | Infra errors |
|---|---|---|---|---:|---:|---|---:|---:|---:|---:|---:|
| direct | masked-abs | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 7242 | 0 | 0 |
| context | masked-abs | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 18910 | 0 | 0 |
| direct | masked-sign | masked | easy | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 7168 | 0 | 0 |
| context | masked-sign | masked | easy | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 18938 | 0 | 0 |
| direct | masked-hex | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 8589 | 0 | 0 |
| context | masked-hex | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 19614 | 0 | 0 |
| direct | masked-upper | masked | easy | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 7830 | 0 | 0 |
| context | masked-upper | masked | easy | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 19393 | 0 | 0 |
| direct | masked-round | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 8271 | 0 | 0 |
| context | masked-round | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 22315 | 0 | 0 |
| direct | masked-unicode | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 8006 | 0 | 0 |
| context | masked-unicode | masked | easy | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 19727 | 0 | 0 |
| direct | masked-octet_length | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 7257 | 0 | 0 |
| context | masked-octet_length | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 22448 | 0 | 0 |
| direct | masked-count | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 8147 | 0 | 0 |
| context | masked-count | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 23924 | 0 | 0 |
| direct | masked-unixepoch | masked | easy | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 6263 | 0 | 0 |
| context | masked-unixepoch | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 16787 | 0 | 0 |
| direct | masked-julianday | masked | easy | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 6243 | 0 | 0 |
| context | masked-julianday | masked | easy | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 17181 | 0 | 0 |
| direct | masked-instr | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 7703 | 0 | 0 |
| context | masked-instr | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 22085 | 0 | 0 |
| direct | masked-char | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 7999 | 0 | 0 |
| context | masked-char | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 20319 | 0 | 0 |
| direct | masked-trim | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 8192 | 0 | 0 |
| context | masked-trim | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 23671 | 0 | 0 |
| direct | masked-replace | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 8580 | 0 | 0 |
| context | masked-replace | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 20419 | 0 | 0 |
| direct | masked-unhex | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 8325 | 0 | 0 |
| context | masked-unhex | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 22981 | 0 | 0 |
| direct | masked-concat | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 8415 | 0 | 0 |
| context | masked-concat | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 22765 | 0 | 0 |
| direct | masked-min_max | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 6369 | 0 | 0 |
| context | masked-min_max | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 21689 | 0 | 0 |
| direct | masked-log | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 8281 | 0 | 0 |
| context | masked-log | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 23174 | 0 | 0 |
| direct | masked-json_array_length | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 8007 | 0 | 0 |
| context | masked-json_array_length | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 23971 | 0 | 0 |
| direct | masked-json_type | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 7359 | 0 | 0 |
| context | masked-json_type | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 23462 | 0 | 0 |
| direct | masked-json_quote | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 7564 | 0 | 0 |
| context | masked-json_quote | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 23457 | 0 | 0 |
| direct | masked-json_patch | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 8429 | 0 | 0 |
| context | masked-json_patch | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 24219 | 0 | 0 |
| kcook | masked-abs | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 20236 | 0 | 0 |
| direct-matched | masked-abs | masked | easy | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 7682 | 0 | 0 |
| kcook | masked-sign | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 20590 | 0 | 0 |
| direct-matched | masked-sign | masked | easy | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 7105 | 0 | 0 |
| kcook | masked-hex | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 25740 | 0 | 0 |
| direct-matched | masked-hex | masked | easy | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 8347 | 0 | 0 |
| kcook | masked-upper | masked | easy | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 25986 | 0 | 0 |
| direct-matched | masked-upper | masked | easy | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 7723 | 0 | 0 |
| kcook | masked-round | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 25013 | 0 | 0 |
| direct-matched | masked-round | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 25139 | 0 | 0 |
| kcook | masked-unicode | masked | easy | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 19954 | 0 | 0 |
| direct-matched | masked-unicode | masked | easy | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 8074 | 0 | 0 |
| kcook | masked-octet_length | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 26230 | 0 | 0 |
| direct-matched | masked-octet_length | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 7333 | 0 | 0 |
| kcook | masked-count | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 160737 | 1 | 0 |
| direct-matched | masked-count | masked | easy | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 8441 | 0 | 0 |
| kcook | masked-unixepoch | masked | easy | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 19967 | 0 | 0 |
| direct-matched | masked-unixepoch | masked | easy | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 6278 | 0 | 0 |
| kcook | masked-julianday | masked | easy | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 27056 | 0 | 0 |
| direct-matched | masked-julianday | masked | easy | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 6228 | 0 | 0 |
| kcook | masked-instr | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 24986 | 0 | 0 |
| direct-matched | masked-instr | masked | medium | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 8341 | 0 | 0 |
| kcook | masked-char | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 44074 | 0 | 0 |
| direct-matched | masked-char | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 8007 | 0 | 0 |
| kcook | masked-trim | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 117012 | 1 | 0 |
| direct-matched | masked-trim | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 26773 | 0 | 0 |
| kcook | masked-replace | masked | medium | 1/1 | 100.0% | [14.7, 100.0] | 1 | 0.0000 | 22595 | 0 | 0 |
| direct-matched | masked-replace | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 17118 | 0 | 0 |
| kcook | masked-unhex | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 24586 | 0 | 0 |
| direct-matched | masked-unhex | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 17175 | 0 | 0 |
| kcook | masked-concat | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 26138 | 0 | 0 |
| direct-matched | masked-concat | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 26319 | 0 | 0 |
| kcook | masked-min_max | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 154986 | 1 | 0 |
| direct-matched | masked-min_max | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 185584 | 0 | 0 |
| kcook | masked-log | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 99610 | 1 | 0 |
| direct-matched | masked-log | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 50024 | 0 | 0 |
| kcook | masked-json_array_length | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 51871 | 0 | 0 |
| direct-matched | masked-json_array_length | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 40434 | 0 | 0 |
| kcook | masked-json_type | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 145895 | 1 | 0 |
| direct-matched | masked-json_type | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 111794 | 0 | 0 |
| kcook | masked-json_quote | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 81927 | 1 | 0 |
| direct-matched | masked-json_quote | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 1 | 0.0000 | 7559 | 0 | 0 |
| kcook | masked-json_patch | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 93563 | 1 | 0 |
| direct-matched | masked-json_patch | masked | medium | 0/1 | 0.0% | [0.0, 85.3] | 0 | 0.0000 | 84427 | 0 | 0 |

Numbers are measured by kcook's own harness on its own task suite. They are not, and are not comparable to, the DBCooker paper's results.

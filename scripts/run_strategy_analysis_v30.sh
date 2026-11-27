#!/usr/bin/env bash
set -euo pipefail

go run ./cmd/ssq-predict -strategy-analysis \\
  -data data/raw/ssq_history_800.csv \\
  -test-periods 200 \\
  -min-train 100 \\
  -random-reps 500 \\
  -bootstrap 10000 \\
  -block-length 5 \\
  -recent-short 30 \\
  -recent-long 100 \\
  -decay-half-life 45 \\
  -red-prior 10 \\
  -blue-prior 5 \\
  -candidate-pool 2500 \\
  -candidate-attempts 3000 \\
  -max-overlap 3 \\
  -strategy-counts 2,2,2,3,3,2,3,3 \\
  -seed 20261126

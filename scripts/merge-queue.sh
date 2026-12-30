#!/usr/bin/env bash
# scripts/merge-queue.sh
#
# Mark pull requests ready to merge, and see or stop the queue that merges
# them. Without arguments it lists the commands. Everything it does is in
# backend/cmd/merge-queue; this only runs that from any directory.

set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../backend"
exec go run ./cmd/merge-queue "$@"

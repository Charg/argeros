#!/usr/bin/env bash
# Run the site locally (cmd/site) on :8080, /healthz on :8081, with its data in .scratch/data.
# Extra args go to cmd/site, e.g. `just serve -addr :9090`.

# shellcheck source=hack/tools.sh
source "$(dirname "${BASH_SOURCE[0]}")/tools.sh"

require_tools go

cd "${REPO_ROOT}"
mkdir -p .scratch/data
go run ./cmd/site -data .scratch/data "$@"

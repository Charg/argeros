#!/usr/bin/env bash
# Redraw the home page scene (cmd/scene) into assets/scene/ and the events props into
# internal/events/static/pixel/. Extra args go to cmd/scene, e.g.
# `just scene -preview .scratch/scene.png -at 9.5 -night` to also write an enlarged PNG of one moment,
# or `just scene -props-preview .scratch/props.png` for the props.

# shellcheck source=hack/tools.sh
source "$(dirname "${BASH_SOURCE[0]}")/tools.sh"

require_tools go

cd "${REPO_ROOT}"
go run ./cmd/scene -out assets/scene -props internal/events/static/pixel "$@"

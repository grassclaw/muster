#!/usr/bin/env bash
# Copyright 2026 The muster Authors.
# Verify every Go source file carries the Apache-2.0 license boilerplate.
set -euo pipefail
cd "$(dirname "$0")/.."

missing=0
while IFS= read -r f; do
	if ! grep -q "Copyright 2026 The muster Authors." "$f" || ! grep -q "Apache License, Version 2.0" "$f"; then
		echo "missing Apache-2.0 header: $f" >&2
		missing=1
	fi
done < <(find . -name '*.go' -not -path './.git/*' | sort)

[ "$missing" -eq 0 ] || exit 1

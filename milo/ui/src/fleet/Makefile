# Copyright 2026 The Chromium Authors
# Use of this source code is governed by a BSD-style license that can be
# found in the LICENSE file.

NODE_BIN := $(shell \
	sort_cmd="sort -r"; sort -V </dev/null >/dev/null 2>&1 && sort_cmd="sort -V -r"; \
	for bin in $$(command -v node 2>/dev/null) \
	           "$(abspath ../../../../../../../cipd/bin/node)" \
	           $$(ls -d "$${NVM_DIR:-$$HOME/.nvm}"/versions/node/*/bin/node 2>/dev/null | $$sort_cmd); do \
		if [ -x "$$bin" ] && "$$bin" --experimental-strip-types -e "const _: number = 0" >/dev/null 2>&1; then \
			printf "%s\n" "$$bin"; exit 0; \
		fi; \
	done; \
	echo node)

.PHONY: gen build-prototype deploy-ui-demo

gen:
	./gen_ts_proto.sh

deploy-ui-demo:
	NODE_OPTIONS=--max-old-space-size=4096 $(MAKE) -C ../.. deploy-ui-demo

build-prototype:
	PATH="$(dir $(NODE_BIN)):$$PATH" "$(NODE_BIN)" --experimental-strip-types ./scripts/build_prototype.ts \
		--slug "$${SLUG:-tot-fleet-console}" \
		--title "$${TITLE:-Fleet Console Prototype}" \
		--description "$${DESC:-Standalone Fleet Console static UI mock}" \
		--route "$${ROUTE:-/ui/fleet/p/chromeos/devices}"

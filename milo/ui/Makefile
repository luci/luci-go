VITE_FLEET_CONSOLE_HOST ?= fleet-console-dev-1037063051440.us-central1.run.app

default: help

help:
	@echo "Available commands:"
	@sed -n '/^[a-zA-Z0-9_]*:/s/:.*//p' <Makefile

# Note: prefer using a Makefile command over package.json scripts when running
# commands in bots so we can document the usage of those commands. This prevents
# us from accidentally breaking commands that a bot relies on.

# Used to run lint in a builder (see https://chromium.googlesource.com/infra/infra/+/73ad16cffae6eb25bb30cba6da1a91dc777b2a43/recipes/recipes/infra_frontend_tester.py#127).
lint:
	npm run lint

# Used to type check in a builder.
type-check:
	npm run type-check

format:
	npm run lint -- --fix

# Used to run unit tests in a builder (see https://chromium.googlesource.com/infra/infra/+/73ad16cffae6eb25bb30cba6da1a91dc777b2a43/recipes/recipes/infra_frontend_tester.py#135).
# The acutal builder uses `npm run test` directly. Still document it here so we
# less likely to accidentally change `test` script and break the unit test
# builder.
test:
	npm run test

check-tests:
	@echo "Usage: make check-tests <test_matcher> [options]"
	@echo "Example: make check-tests milo/ui/src/clusters/components/cluster/cluster_analysis_section/overview_tab/overview_tab.test.tsx -- -n 10"
	go run ./scripts/check_tests.go $(filter-out $@,$(MAKECMDGOALS))

.PHONY: check-tests

# Used to build
# * release tarballs (see https://chromium.googlesource.com/infra/luci/luci-go/+/refs/heads/main/build/gae/luci-milo-ui.yaml).
# * preview server assets when running integration tests.
# * release tarballs when runening presubmit checks to ensure the CL doesn't
#   break the builds (see https://chromium.googlesource.com/infra/infra/+/73ad16cffae6eb25bb30cba6da1a91dc777b2a43/recipes/recipes/infra_frontend_tester.py#128).
build:
	NODE_OPTIONS=--max-old-space-size=4096 npm run build

# Regenerate TypeScript protos on the frontend
gen:
	./scripts/gen_proto.sh

# Used to run integration test in a builder (see https://chromium.googlesource.com/infra/infra/+/73ad16cffae6eb25bb30cba6da1a91dc777b2a43/recipes/recipes/luci_ui_promoter.py#85).
e2e:
	npm run e2e

# Provided for convience.
# See up-dev in `../Makefile` for details.
up-dev:
	cd ../ && make up-dev

# Deploys a UI demo.
#
# Comapring to `up-dev`, this is much faster because it only deploys the
# required UI service and does not run `npm ci` (which means you need to ensure
# the dependencies are installed).
# It also overrides the Milo host so the UI does not talk to the demo version of
# the Milo API service which may not exist.
# Pass DEMO_SLOT=oauth-demo to deploy to the allowlisted OAuth demo subdomain.
deploy-ui-demo:
ifneq ($(DEMO_SLOT),)
ifneq ($(DEMO_SLOT),oauth-demo)
	@echo "Unsupported DEMO_SLOT (supported: oauth-demo)" >&2; exit 1
endif
endif
	export VITE_OVERRIDE_MILO_HOST=staging.milo.api.luci.app && export VITE_FLEET_CONSOLE_HOST=$(VITE_FLEET_CONSOLE_HOST) && npm run build
ifeq ($(DEMO_SLOT),oauth-demo)
	echo "Uploading demo oauth-demo to GCS..."; gcloud storage rsync --cache-control=no-cache --recursive --delete-unmatched-destination-objects dist/ gs://luci-milo-dev-temp/oauth-demo/latest/ && echo "View at: https://oauth-demo-dot-luci-milo-dev.appspot.com/ui/"
else
	export DEMO_ID=$$(git config --get branch.$$(git branch --show-current).gerritissue 2>/dev/null || date +%s); echo "Uploading demo c$$DEMO_ID to GCS..."; gcloud storage rsync --cache-control=no-cache --recursive --delete-unmatched-destination-objects dist/ gs://luci-milo-dev-temp/c$$DEMO_ID/latest/ && echo "View at: https://c$$DEMO_ID-dot-luci-milo-dev.appspot.com/ui/"
endif

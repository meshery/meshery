# Copyright Meshery Authors
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#    http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

include install/Makefile.core.mk
include install/Makefile.show-help.mk

#-----------------------------------------------------------------------------
# Install artifact generation
#-----------------------------------------------------------------------------
.PHONY: providers-propagate providers-check

## Propagate remote providers defined in install/providers.env to every generated install artifact.
providers-propagate:
	python3 install/scripts/sync-provider-urls.py

## Verify that the install artifacts are in sync with the list of remote providers in  install/providers.env.
providers-check:
	python3 install/scripts/sync-provider-urls.py --check

#-----------------------------------------------------------------------------
# Docker-based Builds
#-----------------------------------------------------------------------------
.PHONY: docker-build docker-local-cloud docker-cloud docker-playground-build docker-testing-env-build docker-testing-env

## Build Meshery Server and UI container.
docker-build:
	# `make docker-build` builds Meshery inside of a multi-stage Docker container.
	# This method does NOT require that you have Go, NPM, etc. installed locally.
	DOCKER_BUILDKIT=1 docker build -f install/docker/Dockerfile -t meshery/meshery --build-arg TOKEN=$(GLOBAL_TOKEN) --build-arg GIT_COMMITSHA=$(GIT_COMMITSHA) --build-arg GIT_VERSION=$(GIT_VERSION) --build-arg RELEASE_CHANNEL=${RELEASE_CHANNEL} .

## Build Meshery Server and UI container in Playground mode.
docker-playground-build:
	# `make docker-playground-build` builds Meshery inside of a multi-stage Docker container.
	# This method does NOT require that you have Go, NPM, etc. installed locally.
	DOCKER_BUILDKIT=1 docker build -f install/docker/Dockerfile -t meshery/meshery --build-arg TOKEN=$(GLOBAL_TOKEN) --build-arg GIT_COMMITSHA=$(GIT_COMMITSHA) --build-arg GIT_VERSION=$(GIT_VERSION) --build-arg RELEASE_CHANNEL=${RELEASE_CHANNEL} --build-arg PROVIDER=$(LOCAL_PROVIDER) --build-arg PROVIDER_BASE_URLS=$(REMOTE_PROVIDER_URLS) --build-arg PLAYGROUND=true .

## Build Meshery Server and UI container for e2e testing.
docker-testing-env-build:
	# `make docker-build` builds Meshery inside of a multi-stage Docker container.
	# This method does NOT require that you have Go, NPM, etc. installed locally.
	DOCKER_BUILDKIT=1 docker build -f install/docker/testing/Dockerfile -t meshery/meshery-testing-env --build-arg GIT_VERSION=$(GIT_VERSION) .

## Meshery Cloud for user authentication.
## Runs Meshery in a container locally and points to locally-running
docker-local-cloud:
	(docker rm -f meshery) || true
	docker run --name meshery -d \
	--link meshery-cloud:meshery-cloud \
	-e PROVIDER_BASE_URLS=$(REMOTE_PROVIDER_LOCAL) \
	-e DEBUG=true \
	-e ADAPTER_URLS="$(ADAPTER_URLS)" \
	-e KEYS_PATH=$(KEYS_PATH) \
	-p 9081:8080 \
	meshery/meshery ./meshery

## Runs Meshery in a container locally and points to remote
## Remote Provider for user authentication.
docker-cloud:
	(docker rm -f meshery) || true
	docker run --name meshery -d \
	-e PROVIDER_BASE_URLS=$(REMOTE_PROVIDER_URLS) \
	-e DEBUG=true \
	-e ADAPTER_URLS="$(ADAPTER_URLS)" \
	-e KEYS_PATH=$(KEYS_PATH) \
	-v meshery-config:/home/appuser/.meshery/config \
  -v $(HOME)/.kube:/home/appuser/.kube:ro \
	-p 9081:8080 \
	meshery/meshery ./meshery

## Runs Meshery in a container locally and points to remote
## Remote Provider for user authentication.
docker-testing-env:
	docker run --rm --name mesherytesting  -d \
	-e PROVIDER_BASE_URLS=$(REMOTE_PROVIDER_URLS) \
	-e DEBUG=true \
	-e ADAPTER_URLS="$(ADAPTER_URLS)" \
	-e KEYS_PATH=$(KEYS_PATH) \
	-v meshery-config:/home/appuser/.meshery/config \
  -v $(HOME)/.kube:/home/appuser/.kube:ro \
	-p 9081:8080 \
	meshery/meshery-testing-env ./meshery

#-----------------------------------------------------------------------------
# Meshery Server Native Builds
#-----------------------------------------------------------------------------
.PHONY: server server-local server-skip-compgen server-no-content golangci proto-build error build-server server-binary server-binary-local

run-local: server-local error

## Build and run Meshery Server on your local machine
## and point to (expect) a locally running Remote Provider
## for user authentication.
server-local: dep-check
	cd server; cd cmd; go clean; go mod tidy; \
	BUILD="$(GIT_VERSION)" \
	PROVIDER_BASE_URLS=$(REMOTE_PROVIDER_LOCAL) \
	PORT=9081 \
	DEBUG=true \
	ADAPTER_URLS="$(ADAPTER_URLS)" \
	APP_PATH=$(APPLICATIONCONFIGPATH) \
	OTEL_CONFIG=$(OTEL_CONFIG) \
	KEYS_PATH=$(KEYS_PATH) \
	go run main.go error.go instance_id.go provider_registration.go

## Build Meshery Server on your local machine.
build-server: dep-check
	cd server; cd cmd; go mod tidy; cd "../.."
	BUILD="$(GIT_VERSION)" \
	PROVIDER_BASE_URLS=$(REMOTE_PROVIDER_URLS) \
	PORT=9081 \
	DEBUG=true \
	ADAPTER_URLS="$(ADAPTER_URLS)" \
	APP_PATH=$(APPLICATIONCONFIGPATH) \
	KEYS_PATH=$(KEYS_PATH) \
	GOPROXY=https://proxy.golang.org,direct GO111MODULE=on go build ./server/cmd/main.go ./server/cmd/error.go ./server/cmd/instance_id.go ./server/cmd/provider_registration.go
	chmod +x ./main

## Running the meshery server using binary.
server-binary:
	cd server/cmd; \
	BUILD="$(GIT_VERSION)" \
	PROVIDER_BASE_URLS=$(REMOTE_PROVIDER_URLS) \
	PORT=9081 \
	DEBUG=true \
	ADAPTER_URLS="$(ADAPTER_URLS)" \
	APP_PATH=$(APPLICATIONCONFIGPATH) \
	KEYS_PATH=$(KEYS_PATH) \
	../../main; cd ../../

## Running the meshery server using binary with local provider.
server-binary-local:
	cd server/cmd; \
	BUILD="$(GIT_VERSION)" \
	PROVIDER_BASE_URLS=$(REMOTE_PROVIDER_LOCAL) \
	PORT=9081 \
	DEBUG=true \
	ADAPTER_URLS="$(ADAPTER_URLS)" \
	APP_PATH=$(APPLICATIONCONFIGPATH) \
	KEYS_PATH=$(KEYS_PATH) \
	../../main; cd ../../

## Build and run Meshery Server on your local machine
## and point to Remote Provider in staging environment
server-stg: dep-check
	cd server; cd cmd; go mod tidy; \
	BUILD="$(GIT_VERSION)" \
	PROVIDER_BASE_URLS=$(MESHERY_CLOUD_STAGING) \
	PORT=9081 \
	DEBUG=true \
	ADAPTER_URLS="$(ADAPTER_URLS)" \
	APP_PATH=$(APPLICATIONCONFIGPATH) \
	KEYS_PATH=$(KEYS_PATH) \
	go run main.go error.go instance_id.go provider_registration.go;

## Build and run Meshery Server on your local machine.
server: dep-check
	cd server; cd cmd; go mod tidy; \
	BUILD="$(GIT_VERSION)" \
	PROVIDER_BASE_URLS=$(REMOTE_PROVIDER_URLS) \
	PORT=$(PORT) \
	DEBUG=true \
	OTEL_CONFIG=$(OTEL_CONFIG) \
	PROVIDER_CAPABILITIES_FILEPATH=$(PROVIDER_CAPABILITIES_FILEPATH) \
	APP_PATH=$(APPLICATIONCONFIGPATH) \
	KEYS_PATH=$(KEYS_PATH) \
	MESHSYNC_DEFAULT_DEPLOYMENT_MODE=$${MESHSYNC_DEFAULT_DEPLOYMENT_MODE:-operator} \
	go run main.go error.go instance_id.go provider_registration.go;

## Build and run Meshery Server with some Meshery Adapters on your local machine.
server-with-adapters: dep-check
	cd server; cd cmd; go mod tidy; \
	BUILD="$(GIT_VERSION)" \
	PROVIDER_BASE_URLS=$(REMOTE_PROVIDER_URLS) \
	PORT=9081 \
	DEBUG=true \
	ADAPTER_URLS="$(ADAPTER_URLS)" \
	APP_PATH=$(APPLICATIONCONFIGPATH) \
	KEYS_PATH=$(KEYS_PATH) \
	go run main.go error.go instance_id.go provider_registration.go;

## Build and run Meshery Server on your local machine.
## Disable deployment of the Meshery Operator to your Kubernetes cluster(s).
server-without-operator: dep-check
	cd server; cd cmd; go mod tidy; \
	BUILD="$(GIT_VERSION)" \
	PROVIDER_BASE_URLS=$(REMOTE_PROVIDER_URLS) \
	PORT=9081 \
	DISABLE_OPERATOR=true \
	DEBUG=true \
	ADAPTER_URLS="$(ADAPTER_URLS)" \
	APP_PATH=$(APPLICATIONCONFIGPATH) \
	KEYS_PATH=$(KEYS_PATH) \
	go run main.go error.go instance_id.go provider_registration.go;

## Build and run Meshery Server with no Kubernetes components on your local machine.
server-skip-compgen:
	cd server; cd cmd; go mod tidy; \
	BUILD="$(GIT_VERSION)" \
	PROVIDER_BASE_URLS=$(REMOTE_PROVIDER_URLS) \
	PORT=9081 \
	DEBUG=true \
	ADAPTER_URLS="$(ADAPTER_URLS)" \
	APP_PATH=$(APPLICATIONCONFIGPATH) \
 	SKIP_COMP_GEN=true \
	KEYS_PATH=$(KEYS_PATH) \
	go run main.go error.go instance_id.go provider_registration.go;

## Build and run Meshery Server on your local machine.
## Do not generate and register Kubernetes models.
server-without-k8s: dep-check
	cd server; cd cmd; go mod tidy; \
	BUILD="$(GIT_VERSION)" \
	REGISTER_STATIC_K8S=false \
	PROVIDER_BASE_URLS=$(REMOTE_PROVIDER_URLS) \
	PORT=9081 \
	DEBUG=true \
	ADAPTER_URLS="$(ADAPTER_URLS)" \
	APP_PATH=$(APPLICATIONCONFIGPATH) \
	KEYS_PATH=$(KEYS_PATH) \
	go run main.go error.go instance_id.go provider_registration.go;

server-remote-provider: dep-check
	cd server; cd cmd; go mod tidy; \
	BUILD="$(GIT_VERSION)" \
	PROVIDER=$(REMOTE_PROVIDER) \
	PROVIDER_BASE_URLS=$(REMOTE_PROVIDER_URLS) \
	PORT=9081 \
	DEBUG=true \
	ADAPTER_URLS="$(ADAPTER_URLS)" \
	APP_PATH=$(APPLICATIONCONFIGPATH) \
	KEYS_PATH=$(KEYS_PATH) \
	go run main.go error.go instance_id.go provider_registration.go;

server-local-provider: dep-check
	cd server; cd cmd; go mod tidy; \
	BUILD="$(GIT_VERSION)" \
	PROVIDER=$(LOCAL_PROVIDER) \
	PROVIDER_BASE_URLS=$(MESHERY_CLOUD_DEV) \
	PORT=9081 \
	DEBUG=true \
	ADAPTER_URLS="$(ADAPTER_URLS)" \
	APP_PATH=$(APPLICATIONCONFIGPATH) \
	KEYS_PATH=$(KEYS_PATH) \
	go run main.go error.go instance_id.go provider_registration.go;

## Build and run Meshery Server with no seed content.
server-no-content:
	cd server; cd cmd; go mod tidy; \
	BUILD="$(GIT_VERSION)" \
	PROVIDER_BASE_URLS=$(REMOTE_PROVIDER_URLS) \
	PORT=9081 \
	DEBUG=true \
	ADAPTER_URLS="$(ADAPTER_URLS)" \
	APP_PATH=$(APPLICATIONCONFIGPATH) \
	SKIP_DOWNLOAD_CONTENT=true \
	KEYS_PATH=$(KEYS_PATH) \
	go run main.go error.go instance_id.go provider_registration.go;

server-playground: dep-check
	cd server; cd cmd; go mod tidy; \
	BUILD="$(GIT_VERSION)" \
	PROVIDER=$(REMOTE_PROVIDER) \
	PROVIDER_BASE_URLS=$(REMOTE_PROVIDER_URLS) \
	PORT=9081 \
	DEBUG=true \
	ADAPTER_URLS="$(ADAPTER_URLS)" \
	APP_PATH=$(APPLICATIONCONFIGPATH) \
	PLAYGROUND=true \
	KEYS_PATH=$(KEYS_PATH) \
	go run main.go error.go instance_id.go provider_registration.go;

## Lint check Meshery Server.
golangci: error dep-check
	golangci-lint run --config=.github/.golangci.yml --timeout=10m
	go run ./server/internal/lint/orderby/cmd/orderbylint ./...


#-----------------------------------------------------------------------------
# Local verification: reproduce the required Go checks from
# .github/workflows/go-testing-ci.yml so failures surface before you push.
# Lint reports only new issues, and gofmt/DCO look only at your changes, so
# `make verify` passes on a clean master like the CI jobs do on a PR.
#-----------------------------------------------------------------------------

# Upstream ref compared against. Override if your upstream is not origin:
# make verify VERIFY_BASE=upstream/master
VERIFY_BASE ?= origin/master

.PHONY: verify verify-fmt verify-dco verify-lint verify-orderby verify-test

## Run the required Go checks locally (RACE=1 adds -race).
verify: verify-fmt verify-dco verify-lint verify-orderby verify-test
	@echo "verify: all checks passed"

verify-fmt:
	@echo "verify: gofmt (changed files)"
	@set -e; \
	git rev-parse --verify --quiet '$(VERIFY_BASE)^{commit}' >/dev/null || { echo "unknown VERIFY_BASE: $(VERIFY_BASE)"; exit 1; }; \
	list=$$(mktemp); trap 'rm -f "$$list"' EXIT; \
	git diff -z --name-only --diff-filter=ACMR $(VERIFY_BASE)...HEAD -- '*.go' > "$$list"; \
	files=""; \
	if [ -s "$$list" ]; then files=$$(xargs -0 gofmt -l < "$$list"); fi; \
	if [ -n "$$files" ]; then echo "needs gofmt:"; echo "$$files"; exit 1; fi

verify-dco:
	@echo "verify: DCO (commits ahead of $(VERIFY_BASE))"
	@set -e; \
	git rev-parse --verify --quiet '$(VERIFY_BASE)^{commit}' >/dev/null || { echo "unknown VERIFY_BASE: $(VERIFY_BASE)"; exit 1; }; \
	commits=$$(git rev-list --no-merges $(VERIFY_BASE)..HEAD); \
	bad=""; \
	for c in $$commits; do \
		signers=$$(git log -1 --format='%(trailers:key=Signed-off-by,valueonly)' $$c); \
		a=$$(git log -1 --format='%an <%ae>' $$c); \
		m=$$(git log -1 --format='%cn <%ce>' $$c); \
		if printf '%s\n' "$$signers" | grep -qxF -e "$$a" -e "$$m"; then continue; fi; \
		cands=$$(git log -F --grep="hereby add my Signed-off-by to this commit: $$c" --format=%H $(VERIFY_BASE)..HEAD); \
		ok=0; \
		for r in $$cands; do \
			ra=$$(git log -1 --format='%an <%ae>' $$r); \
			[ "$$ra" = "$$a" ] || continue; \
			rsig=$$(git log -1 --format='%(trailers:key=Signed-off-by,valueonly)' $$r); \
			rbody=$$(git log -1 --format=%B $$r); \
			if printf '%s\n' "$$rbody" | grep -qxF "I, $$a, hereby add my Signed-off-by to this commit: $$c" && printf '%s\n' "$$rsig" | grep -qxF -e "$$a"; then ok=1; break; fi; \
		done; \
		if [ "$$ok" -eq 1 ]; then continue; fi; \
		bad="$$bad$$(git log -1 --format='%n%h %s' $$c)"; \
	done; \
	if [ -n "$$bad" ]; then printf 'commits without a valid Signed-off-by:%s\n' "$$bad"; exit 1; fi

verify-lint:
	@echo "verify: golangci-lint (server, server/tools, mesheryctl)"
	cd server && golangci-lint run --config=../.github/.golangci.yml --timeout=10m --new-from-merge-base=$(VERIFY_BASE)
	cd server/tools && golangci-lint run --config=../../.github/.golangci.yml --timeout=10m --new-from-merge-base=$(VERIFY_BASE)
	cd mesheryctl && golangci-lint run --config=../.github/.golangci.yml --timeout=10m --new-from-merge-base=$(VERIFY_BASE)

verify-orderby:
	@echo "verify: ORDER BY lint"
	go run ./server/internal/lint/orderby/cmd/orderbylint ./...

verify-test:
	@echo "verify: go test --short"
	go test --short $(if $(RACE),-race) ./server/... ./mesheryctl/...
	cd server/tools && go test --short $(if $(RACE),-race) -count=1 ./...

## Build Meshery's protobufs.
proto-build:
	# see https://developers.google.com/protocol-buffers/docs/reference/go-generated
	# see https://grpc.io/docs/languages/go/quickstart/
	export PATH=$(PATH):$(GOBIN)
	go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
	go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
	protoc --proto_path=server/meshes --go_out=server/meshes --go_opt=paths=source_relative --go-grpc_out=server/meshes --go-grpc_opt=paths=source_relative meshops.proto

## Analyze error codes
error: dep-check
	go run github.com/meshery/meshkit/cmd/errorutil -d . analyze -i ./server/helpers -o ./server/helpers --skip-dirs mesheryctl

## Runs meshkit error utility to update error codes for meshery server only.
error-util:
	go run github.com/meshery/meshkit/cmd/errorutil -d . --skip-dirs mesheryctl update -i ./server/helpers/ -o ./server/helpers

## Build Meshery UI; Build and run Meshery Server on your local machine.
ui-server: ui-meshery-build ui-provider-build server

## Build Meshery UI, Server, and point to locally hosted Remote Provider
ui-server-local: ui-meshery-build ui-provider-build server-local

#-----------------------------------------------------------------------------
# Meshery UI Native Builds.
#-----------------------------------------------------------------------------
.PHONY: ui-setup ui ui-meshery-build ui-provider ui-lint ui-provider ui-meshery ui-build ui-provider-build ui-provider-test

## Install dependencies for building Meshery UI.
ui-setup: dep-check-node
	cd ui; npm i; cd ..
	cd provider-ui; npm i; cd ..

## Clean Install dependencies for building Meshery UI.
ui-setup-ci: dep-check-node
	cd ui && npm ci

## Run Meshery UI on your local machine. Listen for changes.
ui: dep-check-node
	cd ui; npm run dev; cd ..;

## Run Meshery Provider UI  on your local machine. Listen for changes.
ui-provider: dep-check-node
	cd provider-ui; npm i; npm run dev; cd ..

## Lint check Meshery UI and Provider UI on your local machine.
ui-lint: dep-check-node
	cd ui; npm i eslint; npx eslint . --fix; cd ..

## Lint check Meshery Provider UI on your local machine.
ui-provider-lint: dep-check-node
	cd provider-ui && npm i eslint && npx eslint .

## Test Meshery Provider UI on your local machine.
ui-provider-test: dep-check-node
	cd provider-ui; npm run test; cd ..

## Builds all Meshery UIs  on your local machine.
ui-build: ui-setup policy-engine
	cd ui; npm run lint:fix || echo "Warning: Lint issues detected in ui but continuing build"; npm run build; cd ..
	cd provider-ui; npm run lint:fix || echo "Warning: Lint issues detected in provider-ui but continuing build"; npm run build; cd ..

## Build only Meshery UI on your local machine.
ui-meshery-build: dep-check-node policy-engine
	cd ui; npm run build; cd ..

## Builds only the provider user interface on your local machine
ui-provider-build:
	cd provider-ui; npm i; npm run build; cd ..

## Run Meshery End-to-End Integration Tests against your local Meshery UI (runs in non-interactive mode).
ui-integration-tests: ui-setup
	cd ui; npm run test:e2e:ci:local; cd ..

#-----------------------------------------------------------------------------
# Meshery Docs
#-----------------------------------------------------------------------------
#Incorporating Make docs commands from the Docs Makefile
.PHONY: docs docs-setup docs-build docs-build-production site docs-docker docs-mesheryctl check-go

## Alias target to run Meshery Docs in watch mode.
site: docs
## Alias target to run Meshery Docs once without file watching.
site-serve: docs-serve

## Install docs dependencies.
docs-setup:
	cd docs; npm install

## Run Meshery Docs in watch mode.
docs:
	@$(MAKE) -C docs site

## Run Meshery Docs once without file watching.
docs-serve:
	@$(MAKE) -C docs serve

## Clean build cache and run Meshery Docs in watch mode.
docs-clean:
	@$(MAKE) -C docs clean


## Build Meshery Docs on your local machine.
docs-build:
	@$(MAKE) -C docs build

## Build Meshery Docs for production. BASE_URL is optional.
## Example: make docs-build-production BASE_URL=https://example.com
docs-build-production:
	@$(MAKE) -C docs build-production BASE_URL="$(BASE_URL)"

## Run Meshery Docs in a Docker container. Listen for changes.
docs-docker:
	cd docs; docker run --rm --name meshery-docs -p 1313:1313 -v `pwd`:/src -w /src ghcr.io/gohugoio/hugo:v0.163.3 server -D -F --bind 0.0.0.0

## Build Meshery CLI docs
docs-mesheryctl:
	cd mesheryctl; make docs;

## Validate Go is installed.
check-go:
	@echo "Checking if Go is installed..."
	@command -v go > /dev/null || (echo "Go is not installed. Please install it before proceeding."; exit 1)
	@echo "Go is installed."
#-----------------------------------------------------------------------------
# Meshery Helm Charts
#-----------------------------------------------------------------------------
.PHONY: helm-docs helm-operator-docs helm-meshery-docs helm-operator-lint helm-operator-appversion-check helm-lint
## Generate all Meshery Helm Chart documentation in markdown format.
helm-docs: helm-operator-docs helm-meshery-docs

# WARNING: this overwrites install/kubernetes/helm/meshery-operator/README.md, which is
# hand-maintained. values.yaml has no `# --` comments and there is no README.md.gotmpl,
# so helm-docs would delete that README's "CRD lifecycle" section and every per-value
# description. Read the note at the top of that file before running this.
## Generate Meshery Operator Helm Chart docs. WARNING: overwrites the hand-maintained meshery-operator README - read the note at its top first.
helm-operator-docs: dep-check
	GO111MODULE=on go get github.com/norwoodj/helm-docs/cmd/helm-docs
	$(GOPATH)/bin/helm-docs -c install/kubernetes/helm/meshery-operator

## Generate Meshery Server and Adapters Helm Chart documentation in markdown format.
helm-meshery-docs: dep-check
	GO111MODULE=on go get github.com/norwoodj/helm-docs/cmd/helm-docs
	$(GOPATH)/bin/helm-docs -c install/kubernetes/helm/meshery

## Lint all of Meshery's Helm Charts
helm-lint: helm-operator-lint helm-meshery-lint

## Lint Meshery Operator Helm Chart
helm-operator-lint: helm-operator-appversion-check
	helm lint install/kubernetes/helm/meshery-operator --with-subcharts

## Assert the Meshery Operator chart and its subcharts advertise the same appVersion
helm-operator-appversion-check:
	./install/scripts/check-operator-chart-appversions.sh --self-test
	./install/scripts/check-operator-chart-appversions.sh install/kubernetes/helm/meshery-operator
## Lint Meshery Server and Adapter Helm Charts
helm-meshery-lint:
	helm lint install/kubernetes/helm/meshery --with-subcharts

#-----------------------------------------------------------------------------
# Meshery APIs
#-----------------------------------------------------------------------------
.PHONY: graphql-build

## Build Meshery GraphQl API specifications
graphql-build: dep-check
	cd server; cd internal/graphql; go run -mod=mod github.com/99designs/gqlgen generate



## testing
test-setup-ui:
	cd ui; npx playwright install chromium --with-deps; cd ..

test-ui:
	 touch .env
	 @set -a; source .env; set +a; cd ui; npm run test:e2e ; cd ..

test-e2e-ci:
	 touch .env
	 @set -a; source .env; cd ui; set +a; npm run test:e2e:ci ; cd ..

#-----------------------------------------------------------------------------
# Relationship Policies
#-----------------------------------------------------------------------------
.PHONY: policy-test

## Run the relationship evaluation engine tests
policy-test:
	@echo "Running relationship policy tests..."
	@cd server/policies && go test -v ./...

## Build the Go relationship engine as a wasm binary for browser/extension use
.PHONY: policy-engine
policy-engine: dep-check-go
	@echo "Building policy engine WASM..."
	@cd server/policies/wasm && \
		go mod tidy && \
		GOOS=js GOARCH=wasm go build -trimpath -ldflags="-s -w" -o policy_engine.wasm .
	@cp -f "$$(go env GOROOT)/lib/wasm/wasm_exec.js" server/policies/wasm/wasm_exec.js
	@echo "Patching wasm_exec.js to add process.env polyfill..."
	@tmp=server/policies/wasm/wasm_exec.js.tmp && \
		awk '{ \
			print; \
			if (index($$0, "chdir() { throw enosys(); },") > 0) { \
				print "\t\t\tenv: {},"; \
				found = 1; \
			} \
		} END { exit(found ? 0 : 1) }' server/policies/wasm/wasm_exec.js > "$$tmp" && \
		mv "$$tmp" server/policies/wasm/wasm_exec.js || { \
			rm -f "$$tmp"; \
			echo "Failed to patch server/policies/wasm/wasm_exec.js"; \
			exit 1; \
		}
	@mkdir -p ui/public/static/wasm
	@cp -f server/policies/wasm/policy_engine.wasm ui/public/static/wasm/policy_engine.wasm
	@cp -f server/policies/wasm/wasm_exec.js ui/public/static/wasm/wasm_exec.js
	@if command -v wasm-opt >/dev/null 2>&1; then \
		raw=$$(wc -c < server/policies/wasm/policy_engine.wasm); \
		wasm-opt -Oz --enable-bulk-memory \
			server/policies/wasm/policy_engine.wasm \
			-o server/policies/wasm/policy_engine.wasm; \
		opt=$$(wc -c < server/policies/wasm/policy_engine.wasm); \
		gz=$$(gzip -9 -c server/policies/wasm/policy_engine.wasm | wc -c); \
		printf "wasm-opt: %d -> %d bytes (gzip -9: %d)\n" $$raw $$opt $$gz; \
	else \
		echo "wasm-opt not found (brew install binaryen) — skipping size optimization"; \
	fi
	@echo "Wrote server/policies/wasm/{policy_engine.wasm,wasm_exec.js}"
	@echo "Copied ui/public/static/wasm/{policy_engine.wasm,wasm_exec.js}"


#-----------------------------------------------------------------------------
# Testing - MeshSync Integration Tests (Go)
#-----------------------------------------------------------------------------

## Runs MeshSync integration tests check dependencies script (if docker, kind, kubectl, helm are present)
server-integration-tests-meshsync-check-dependencies:
	./server/integration-tests/meshsync/infrastructure/setup.sh check_dependencies

server-integration-tests-meshsync-setup-cluster:
	./server/integration-tests/meshsync/infrastructure/setup.sh setup_cluster

server-integration-tests-meshsync-setup-connection:
	./server/integration-tests/meshsync/infrastructure/setup.sh setup_connection

## Runs MeshSync integration tests set up script (runs creates a test kind cluster, deploys operator to it)
## docker compose exposes nats on default ports to host, so they must be available
server-integration-tests-meshsync-setup: server-integration-tests-meshsync-setup-cluster server-integration-tests-meshsync-setup-connection

server-integration-tests-meshsync-cleanup-cluster:
	./server/integration-tests/meshsync/infrastructure/setup.sh cleanup_cluster

server-integration-tests-meshsync-cleanup-connection:
	./server/integration-tests/meshsync/infrastructure/setup.sh cleanup_connection

## Runs MeshSync integration tests clean up (stops docker compose and deletes test cluster)
server-integration-tests-meshsync-cleanup: server-integration-tests-meshsync-cleanup-connection server-integration-tests-meshsync-cleanup-cluster

## Runs MeshSync integration tests code itself
server-integration-tests-meshsync-run:
	RUN_INTEGRATION_TESTS=true \
	PATH_TO_SQL_FILE="../../../meshery-integration-test-meshsync-mesherydb.sql" \
	go test -v -count=1 -run Integration ./server/integration-tests/meshsync

## Deploys a small design and checks in the test cluster that its objects arrive, match and are removed again
server-integration-tests-deploy-design:
	./server/integration-tests/meshsync/infrastructure/deploy-design.sh

## Runs MeshSync integration tests full cycle (docker build, setup, run, cleanup)
server-integration-tests-meshsync: docker-build server-integration-tests-meshsync-setup server-integration-tests-meshsync-run server-integration-tests-meshsync-cleanup

#-----------------------------------------------------------------------------
# Testing - UI
#-----------------------------------------------------------------------------
.PHONY: ui-test-setup ui-test ui-test-e2e-full ui-test-e2e-local
## Install Playwright dependencies for UI tests
ui-test-setup: dep-check-node
	cd ui && npx playwright install chromium --with-deps

## Run Meshery UI End-to-End Tests
ui-test: dep-check-node
	 touch .env
	 @set -a; source .env; set +a; cd ui; npm run test:e2e ; cd ..

## Run Meshery UI End-to-End Tests in CI environment (Local and Remote Providers)
ui-test-e2e-full: dep-check-node
	 touch .env
	 @set -a; source .env; set +a; cd ui && npm run test:e2e:ci:full

## Run Meshery UI End-to-End Tests in CI environment (Local Provider)
ui-test-e2e-local: dep-check-node
	 touch .env
	 @set -a; source .env; set +a; cd ui && npm run test:e2e:ci:local

#-----------------------------------------------------------------------------
# Testing - Meshery CLI
#-----------------------------------------------------------------------------
.PHONY: mesheryctl-tests
### Run all Mesheryctl integration tests (Golang)
mesheryctl-tests-int:
	cd mesheryctl && go test ./...
#-----------------------------------------------------------------------------
# Dependencies
#-----------------------------------------------------------------------------
.PHONY: dep-check dep-check-go dep-check-node
#.SILENT: dep-check

INSTALLED_GO_VERSION=$(shell go version)
NODE_PRIMARY_MAJOR=22
NODE_PRIMARY_MINOR=13
NODE_FALLBACK_MAJOR=24
REQUIRED_NODE_VERSION=^$(NODE_PRIMARY_MAJOR).$(NODE_PRIMARY_MINOR).0 || >=$(NODE_FALLBACK_MAJOR)

dep-check: dep-check-go

dep-check-go:

ifeq (,$(findstring $(GOVERSION), $(INSTALLED_GO_VERSION)))
# Only send a warning.
	@echo "Dependency missing: go$(GOVERSION). Ensure 'go$(GOVERSION).x' is installed and available in your 'PATH'"
	@echo "GOVERSION: " $(GOVERSION)
	@echo "INSTALLED_GO_VERSION: " $(INSTALLED_GO_VERSION)
# Force error and stop.
#	$(error Found $(INSTALLED_GO_VERSION). \
#	 Required golang version is: 'go$(GOVERSION).x'. \
#	 Ensure go '$(GOVERSION).x' is installed and available in your 'PATH'.)
endif

dep-check-node:
	@node_version="$$(node --version 2>/dev/null || true)"; \
	if [ -z "$$node_version" ]; then \
		echo "Dependency missing: node. Ensure Node.js '$(REQUIRED_NODE_VERSION)' is installed and available in your 'PATH'"; \
		exit 1; \
	fi; \
	node_version="$${node_version#v}"; \
	node_major="$${node_version%%.*}"; \
	node_minor="$${node_version#*.}"; \
	node_minor="$${node_minor%%.*}"; \
	if ! { [ "$$node_major" -eq "$(NODE_PRIMARY_MAJOR)" ] && [ "$$node_minor" -ge "$(NODE_PRIMARY_MINOR)" ]; } && [ "$$node_major" -lt "$(NODE_FALLBACK_MAJOR)" ]; then \
		echo "Dependency mismatch: Found node v$$node_version. Required Node.js version is '$(REQUIRED_NODE_VERSION)'."; \
		exit 1; \
	fi

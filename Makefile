BINARY_OPERATOR   := forge-operator
BINARY_GATEWAY    := forge-gateway
BINARY_API        := forge-api
BINARY_WEBHOOK    := forge-webhook
BINARY_SAMPLEAPP  := forge-sampleapp

IMG_REPO         ?= krishnachaitanya16
IMG_TAG          ?= $(shell git rev-parse --short HEAD)

CONTROLLER_GEN   := $(shell go env GOPATH)/bin/controller-gen
ENVTEST          := $(shell go env GOPATH)/bin/setup-envtest
ENVTEST_K8S_VER  := 1.31.0

# ─── Build ────────────────────────────────────────────────────────────────────

.PHONY: build
build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/$(BINARY_OPERATOR)   ./cmd/operator
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/$(BINARY_GATEWAY)    ./cmd/gateway
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/$(BINARY_API)        ./cmd/api
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/$(BINARY_WEBHOOK)    ./cmd/webhook
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/$(BINARY_SAMPLEAPP)  ./sampleapp

.PHONY: build-operator build-gateway build-api build-webhook build-sampleapp
build-operator:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/$(BINARY_OPERATOR) ./cmd/operator
build-gateway:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/$(BINARY_GATEWAY) ./cmd/gateway
build-api:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/$(BINARY_API) ./cmd/api
build-webhook:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/$(BINARY_WEBHOOK) ./cmd/webhook
build-sampleapp:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/$(BINARY_SAMPLEAPP) ./sampleapp

# ─── Code quality ─────────────────────────────────────────────────────────────

.PHONY: fmt
fmt:
	go fmt ./...

.PHONY: vet
vet:
	go vet ./...

.PHONY: lint
lint:
	golangci-lint run ./...

.PHONY: check
check: fmt vet helm-lint
	@echo "fmt, vet and helm-lint passed"

.PHONY: helm-lint
helm-lint:
	helm lint charts/forge

# ─── Test ─────────────────────────────────────────────────────────────────────

.PHONY: test
test: envtest
	KUBEBUILDER_ASSETS="$(shell $(ENVTEST) use $(ENVTEST_K8S_VER) --bin-dir /tmp/envtest-bin -p path)" \
	go test -race -count=1 ./...

.PHONY: test-unit
test-unit:
	go test -race -count=1 -short ./...

.PHONY: test-cover
test-cover: envtest
	KUBEBUILDER_ASSETS="$(shell $(ENVTEST) use $(ENVTEST_K8S_VER) --bin-dir /tmp/envtest-bin -p path)" \
	go test -race -count=1 -coverprofile=cover.out ./...
	go tool cover -html=cover.out -o cover.html
	@echo "Coverage report: cover.html"

# ─── Code generation ──────────────────────────────────────────────────────────

.PHONY: generate
generate: controller-gen
	$(CONTROLLER_GEN) object:headerFile="hack/boilerplate.go.txt" paths="./pkg/api/..."

.PHONY: manifests
manifests: controller-gen
	$(CONTROLLER_GEN) crd paths="./pkg/api/..." output:crd:artifacts:config=config/crd
	$(CONTROLLER_GEN) rbac:roleName=forge-operator paths="./pkg/controller/..." output:rbac:artifacts:config=config/rbac

# ─── Docker ───────────────────────────────────────────────────────────────────

.PHONY: docker-build
docker-build:
	docker build -f Dockerfile.operator   -t $(IMG_REPO)/forge-operator:$(IMG_TAG)   .
	docker build -f Dockerfile.gateway    -t $(IMG_REPO)/forge-gateway:$(IMG_TAG)    .
	docker build -f Dockerfile.api        -t $(IMG_REPO)/forge-api:$(IMG_TAG)        .
	docker build -f Dockerfile.webhook    -t $(IMG_REPO)/forge-webhook:$(IMG_TAG)    .
	docker build -f Dockerfile.sampleapp  -t $(IMG_REPO)/forge-sampleapp:$(IMG_TAG)  .

.PHONY: docker-push
docker-push:
	docker push $(IMG_REPO)/forge-operator:$(IMG_TAG)
	docker push $(IMG_REPO)/forge-gateway:$(IMG_TAG)
	docker push $(IMG_REPO)/forge-api:$(IMG_TAG)
	docker push $(IMG_REPO)/forge-webhook:$(IMG_TAG)

.PHONY: docker-push-local
docker-push-local:
	docker tag $(IMG_REPO)/forge-operator:$(IMG_TAG) localhost:5000/forge-operator:$(IMG_TAG)
	docker tag $(IMG_REPO)/forge-gateway:$(IMG_TAG)  localhost:5000/forge-gateway:$(IMG_TAG)
	docker tag $(IMG_REPO)/forge-api:$(IMG_TAG)      localhost:5000/forge-api:$(IMG_TAG)
	docker tag $(IMG_REPO)/forge-webhook:$(IMG_TAG)  localhost:5000/forge-webhook:$(IMG_TAG)
	docker push localhost:5000/forge-operator:$(IMG_TAG)
	docker push localhost:5000/forge-gateway:$(IMG_TAG)
	docker push localhost:5000/forge-api:$(IMG_TAG)
	docker push localhost:5000/forge-webhook:$(IMG_TAG)

# ─── Kubernetes ───────────────────────────────────────────────────────────────

.PHONY: apply-crds
apply-crds:
	kubectl apply -f config/crd/

.PHONY: deploy
deploy: apply-crds
	helm upgrade --install forge charts/forge \
		--set image.tag=$(IMG_TAG) \
		--set image.repository=$(IMG_REPO) \
		--namespace forge-system --create-namespace

.PHONY: undeploy
undeploy:
	helm uninstall forge --namespace forge-system

.PHONY: rollout-status
rollout-status:
	kubectl rollout status deployment/forge-operator -n forge-system --timeout=120s
	kubectl rollout status deployment/forge-gateway  -n forge-system --timeout=120s
	kubectl rollout status deployment/forge-api      -n forge-system --timeout=120s
	kubectl rollout status deployment/forge-webhook  -n forge-system --timeout=120s

# ─── Dev helpers ──────────────────────────────────────────────────────────────

.PHONY: run-operator
run-operator: build-operator
	bin/$(BINARY_OPERATOR)

.PHONY: smoke-test
smoke-test:
	bash hack/smoke-test.sh

.PHONY: clean
clean:
	rm -rf bin/ cover.out cover.html

# ─── Tool installation ────────────────────────────────────────────────────────

.PHONY: controller-gen
controller-gen:
	@test -f $(CONTROLLER_GEN) || \
		go install sigs.k8s.io/controller-tools/cmd/controller-gen@v0.16.1

.PHONY: envtest
envtest:
	@test -f $(ENVTEST) || \
		go install sigs.k8s.io/controller-runtime/tools/setup-envtest@latest

.PHONY: tools
tools: controller-gen envtest
	go install github.com/golangci/golangci-lint/cmd/golangci-lint@v1.61.0

# ─── ELK Stack ────────────────────────────────────────────────────────────────

.PHONY: deploy-elk
deploy-elk:
	helm upgrade --install elk charts/elk \
		--namespace forge-logging --create-namespace \
		--wait --timeout 300s

.PHONY: undeploy-elk
undeploy-elk:
	helm uninstall elk -n forge-logging || true
	kubectl delete namespace forge-logging --ignore-not-found

.PHONY: kibana-dashboards
kibana-dashboards:
	KIBANA_URL=$$(minikube service kibana -n forge-logging --url) \
		bash hack/kibana/import-dashboards.sh

# ─── Help ─────────────────────────────────────────────────────────────────────

.PHONY: help
help:
	@echo "Usage: make <target>"
	@echo ""
	@echo "Build:      build  build-operator  build-gateway  build-api  build-webhook"
	@echo "Quality:    fmt  vet  lint  check"
	@echo "Test:       test  test-unit  test-cover"
	@echo "Generate:   generate  manifests"
	@echo "Docker:     docker-build  docker-push  docker-push-local"
	@echo "Deploy:     apply-crds  deploy  undeploy  rollout-status"
	@echo "ELK:        deploy-elk  undeploy-elk  kibana-dashboards"
	@echo "Tools:      tools  controller-gen  envtest"

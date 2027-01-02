# make: everything that a commit needs
VERSION ?= 0.1.1
IMG ?= ghcr.io/percona-lab/funcache-operator:$(VERSION)
CONTROLLER_GEN = go run sigs.k8s.io/controller-tools/cmd/controller-gen@v0.23.0
ENVTEST = go run sigs.k8s.io/controller-runtime/tools/setup-envtest@release-0.25
ENVTEST_K8S = 1.37
HELM = go run helm.sh/helm/v3/cmd/helm@v3.21.0

all: generate fmt test build

generate: ## code and CRDs from the types, rights from the comments in the code
	$(CONTROLLER_GEN) object:headerFile=hack/boilerplate.go.txt paths=./api/...
	$(CONTROLLER_GEN) crd paths=./api/... output:crd:dir=charts/funcache-operator/crds
	$(CONTROLLER_GEN) rbac:roleName=funcache-operator paths=./internal/... output:rbac:dir=dist
	sed -n '/^rules:/,$$p' dist/role.yaml > charts/funcache-operator/files/rules.yaml

bundle: generate ## all in one file, for kubectl
	( printf 'apiVersion: v1\nkind: Namespace\nmetadata: {name: funcache-operator}\n'; \
	  $(HELM) template funcache-operator charts/funcache-operator -n funcache-operator --include-crds --kube-version 1.37.0 \
	    --set image.repository=$(firstword $(subst :, ,$(IMG))),image.tag=$(lastword $(subst :, ,$(IMG))) ) > dist/bundle.yaml
	mv dist/bundle.yaml deploy/bundle.yaml

fmt:
	gofmt -w api cmd internal
	go vet ./...

test:
	KUBEBUILDER_ASSETS="$$($(ENVTEST) use $(ENVTEST_K8S) -p path)" go test ./... -count=1

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/percona-lab/funcache-operator/internal/controller.Version=$(VERSION)" -o bin/manager ./cmd

.PHONY: all generate bundle fmt test build

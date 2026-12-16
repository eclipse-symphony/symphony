#!/bin/sh
set -eu

output=${1:?usage: build.sh /absolute/path/to/helm}
cd "$(dirname "$0")"
export GOWORK=off CGO_ENABLED=0

helm_version=$(go list -mod=readonly -m -f '{{.Version}}' helm.sh/helm/v3)
kube_version=$(go list -mod=readonly -m -f '{{.Version}}' k8s.io/client-go)
kube_minor=${kube_version#v0.}
kube_minor=${kube_minor%%.*}

exec go build -mod=readonly -trimpath -o "$output" -ldflags "\
  -s -w \
  -X helm.sh/helm/v3/internal/version.version=$helm_version \
  -X helm.sh/helm/v3/internal/version.metadata=symphony \
  -X helm.sh/helm/v3/pkg/lint/rules.k8sVersionMajor=1 \
  -X helm.sh/helm/v3/pkg/lint/rules.k8sVersionMinor=$kube_minor \
  -X helm.sh/helm/v3/pkg/chartutil.k8sVersionMajor=1 \
  -X helm.sh/helm/v3/pkg/chartutil.k8sVersionMinor=$kube_minor" helm.sh/helm/v3/cmd/helm

##
## Copyright (c) Microsoft Corporation.
## Licensed under the MIT license.
## SPDX-License-Identifier: MIT
##

ARG BUILD_BASE_IMAGE=ubuntu:22.04
# Match the build stage and avoid Ubuntu 26.04 env failures under QEMU.
ARG TARGET_BASE_IMAGE=ubuntu:22.04

FROM --platform=$BUILDPLATFORM ${BUILD_BASE_IMAGE} AS build

ARG TARGETPLATFORM
ARG BUILDPLATFORM
ARG TARGETOS
ARG TARGETARCH
ARG FAULT_INJECTION_ENABLED=false
ARG BUILDFLAG=""

ENV CGO_ENABLED=1
ENV GO_VERSION=1.26.12
ENV GOPATH=/go
ENV PATH=$GOPATH/bin:/usr/local/go/bin:$PATH

RUN mkdir /workspace /extensions
COPY ./packages /workspace/packages
COPY ./coa /workspace/coa
COPY ./api /workspace/api
WORKDIR /workspace/api
# File permissions are not preserved when copying files in ADO. 
RUN chmod +x pkg/apis/v1alpha1/providers/target/script/mock-*.sh
ARG BUILD_BASE_IMAGE

# Install necessary build tools, cross-compilers, and Go
RUN if echo "$BUILD_BASE_IMAGE" | grep -q "ubuntu"; then \
    apt-get update && apt-get install -y \
    gcc g++ make cmake curl wget git \
    libssl-dev pkg-config \
    ca-certificates \
    build-essential protobuf-compiler \
    binutils \
    libc6-dev \
    libc6-dev-armhf-cross libc6-dev-arm64-cross \
    zlib1g-dev \
    gcc-arm-linux-gnueabihf gcc-aarch64-linux-gnu \
    && wget https://golang.org/dl/go${GO_VERSION}.linux-amd64.tar.gz \
    && tar -C /usr/local -xzf go${GO_VERSION}.linux-amd64.tar.gz \
    && rm go${GO_VERSION}.linux-amd64.tar.gz; \
fi

# Install Rust and rustup, overriding any existing Rust installation
RUN if [ "$BUILDFLAG" != "azure" ] && echo "$BUILD_BASE_IMAGE" | grep -q "ubuntu"; then \
    curl https://sh.rustup.rs -sSf | sh -s -- -y --no-modify-path \
    && . "$HOME/.cargo/env" \
    && rustup target add armv7-unknown-linux-gnueabihf aarch64-unknown-linux-gnu; \
fi

# Set up Rust environment
ENV PATH=/root/.cargo/bin:$PATH
ENV PROTOC=/usr/bin/protoc

# Build the Rust component
WORKDIR /workspace/api/pkg/apis/v1alpha1/providers/target/rust

# Clean build artifacts from any previous build attempts
RUN if [ "$BUILDFLAG" != "azure" ] && echo "$BUILD_BASE_IMAGE" | grep -q "ubuntu"; then \
    cargo clean; \
fi

# Clean previous build artifacts and build in one step
RUN if [ "$BUILDFLAG" != "azure" ] && echo "$BUILD_BASE_IMAGE" | grep -q "ubuntu"; then \
    cargo clean && \
    if [ "$TARGETARCH" = "arm" ]; then \
        RUSTFLAGS="-C linker=arm-linux-gnueabihf-gcc" \
        cargo build --release --target=armv7-unknown-linux-gnueabihf && \
        cp target/armv7-unknown-linux-gnueabihf/release/*.so /extensions/; \
    elif [ "$TARGETARCH" = "arm64" ]; then \
        RUSTFLAGS="-C linker=aarch64-linux-gnu-gcc" \
        cargo build --release --target=aarch64-unknown-linux-gnu && \
        cp target/aarch64-unknown-linux-gnu/release/*.so /extensions/; \
    else \
        cargo build --release && \
        cp target/release/*.so /extensions/; \
    fi; \
fi

WORKDIR /workspace/api

# Install gofail
RUN if [ "$FAULT_INJECTION_ENABLED" = "true" ]; then \
    go install go.etcd.io/gofail@latest && \
    find /workspace/api -type d | while read -r dir; do gofail enable $dir; done && \
    find /workspace/coa -type d | while read -r dir; do gofail enable $dir; done && \
    cd /workspace/api && go get go.etcd.io/gofail/runtime; \
fi

RUN if [ "$TARGETARCH" = "arm" ]; then \
    CC=arm-linux-gnueabihf-gcc \
    RUSTFLAGS="-C linker=arm-linux-gnueabihf-gcc" \
    CGO_ENABLED=${CGO_ENABLED} GOOS=${TARGETOS} GOARCH=${TARGETARCH} GODEBUG=netdns=cgo go build -tags "$BUILDFLAG" -o /dist/symphony-api; \
elif [ "$TARGETARCH" = "arm64" ]; then \
    CC=aarch64-linux-gnu-gcc \
    CGO_ENABLED=${CGO_ENABLED} GOOS=${TARGETOS} GOARCH=${TARGETARCH} GODEBUG=netdns=cgo go build -tags "$BUILDFLAG" -o /dist/symphony-api; \
else \
    CGO_ENABLED=${CGO_ENABLED} GOOS=${TARGETOS} GOARCH=${TARGETARCH} GODEBUG=netdns=cgo go build -tags "$BUILDFLAG" -o /dist/symphony-api; \
fi

RUN GOOS=${TARGETOS} GOARCH=${TARGETARCH} sh /workspace/packages/helm-cli/build.sh /usr/local/bin/helm

FROM ${TARGET_BASE_IMAGE}

RUN \
    set -x \
    && apt-get update \
    && apt-get install -y openssl ca-certificates curl wget jq android-tools-adb \
    && apt-get upgrade -y \
    && rm -rf /var/lib/apt/lists/*
ADD https://github.com/golang/go/raw/master/lib/time/zoneinfo.zip /zoneinfo.zip
ENV ZONEINFO=/zoneinfo.zip
COPY --from=build /dist /
COPY --from=build /extensions /extensions
COPY --from=build /usr/local/bin/helm /usr/local/bin/helm
ADD ./api/symphony-api.json /
ADD ./api/symphony-api-no-k8s.json /
# --- in the RUNTIME stage, after copying /extensions ---
RUN mkdir -p /usr/local/lib/symphony \
 && cp -a /extensions/*.so /usr/local/lib/symphony/ \
 && printf "/usr/local/lib/symphony\n" > /etc/ld.so.conf.d/symphony.conf \
 && ldconfig
EXPOSE 8080
EXPOSE 8081
ENV LOG_LEVEL=Debug
ENV GOFAIL_HTTP="127.0.0.1:22381"
# ENV CONFIG /symphony-api.json
CMD sh -c 'if [ -f /etc/pki/ca-trust/source/anchors/proxy-cert.crt ]; then update-ca-trust; fi && exec /symphony-api -c $CONFIG -l $LOG_LEVEL'
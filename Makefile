MODULE_NAME := auto_sni_choose_host
OUTPUT := .bin/lib$(MODULE_NAME).so

UNAME_S := $(shell uname -s)
UNAME_M := $(shell uname -m)

ifeq ($(UNAME_S),Darwin)
ENVOY_OS := darwin
DEFAULT_TRUSTED_CA := /etc/ssl/cert.pem
else
ENVOY_OS := linux
DEFAULT_TRUSTED_CA := /etc/ssl/certs/ca-certificates.crt
endif

ifeq ($(UNAME_M),arm64)
ENVOY_ARCH := arm64
else ifeq ($(UNAME_M),aarch64)
ENVOY_ARCH := arm64
else
ENVOY_ARCH := amd64
endif

ENVOY_RELEASE_REPO ?= dio/auto-sni-choose-host
ENVOY_RELEASE_TAG ?= envoy-runtime-hostnames-v1
SHARED_ADDRESS_ENVOY_RELEASE_TAG ?= envoy-runtime-hostnames-shared-address-v1
ENVOY_ASSET ?= envoy-$(ENVOY_OS)-$(ENVOY_ARCH)-runtime-hostnames
SHARED_ADDRESS_ENVOY_ASSET ?= envoy-$(ENVOY_OS)-$(ENVOY_ARCH)-runtime-hostnames-shared-address
ENVOY_BIN ?= .bin/envoy-runtime-hostnames
SHARED_ADDRESS_ENVOY_BIN ?= .bin/envoy-runtime-hostnames-shared-address
TRUSTED_CA ?= $(DEFAULT_TRUSTED_CA)

.PHONY: build check-shared-address clean config download-envoy download-shared-address-envoy \
	request-example request-iana request-shared-a request-shared-b run run-shared-address-envoy \
	run-shared-address-upstream shared-address-config test

build:
	mkdir -p .bin
	CGO_ENABLED=1 go build -buildmode=c-shared -o $(OUTPUT) ./cmd/module

config:
	mkdir -p .bin
	sed 's|@TRUSTED_CA@|$(TRUSTED_CA)|g' config/envoy.yaml.in > .bin/envoy.yaml

shared-address-config:
	mkdir -p .bin
	sed 's|@SHARED_ADDRESS_CA@|$(abspath .bin/shared-address-ca.pem)|g' \
		config/shared-address.yaml.in > .bin/shared-address-envoy.yaml

download-envoy:
	mkdir -p .bin
	@if [ ! -x "$(ENVOY_BIN)" ]; then \
		echo "downloading patched Envoy $(ENVOY_ASSET) from $(ENVOY_RELEASE_REPO)/$(ENVOY_RELEASE_TAG)"; \
		curl -fsSL -L \
			"https://github.com/$(ENVOY_RELEASE_REPO)/releases/download/$(ENVOY_RELEASE_TAG)/$(ENVOY_ASSET)" \
			-o "$(ENVOY_BIN)"; \
		chmod +x "$(ENVOY_BIN)"; \
	fi

download-shared-address-envoy:
	mkdir -p .bin
	@if [ ! -x "$(SHARED_ADDRESS_ENVOY_BIN)" ]; then \
		echo "downloading patched Envoy $(SHARED_ADDRESS_ENVOY_ASSET) from $(ENVOY_RELEASE_REPO)/$(SHARED_ADDRESS_ENVOY_RELEASE_TAG)"; \
		curl -fsSL -L \
			"https://github.com/$(ENVOY_RELEASE_REPO)/releases/download/$(SHARED_ADDRESS_ENVOY_RELEASE_TAG)/$(SHARED_ADDRESS_ENVOY_ASSET)" \
			-o "$(SHARED_ADDRESS_ENVOY_BIN)"; \
		chmod +x "$(SHARED_ADDRESS_ENVOY_BIN)"; \
	fi

run: build config download-envoy
	ENVOY_DYNAMIC_MODULES_SEARCH_PATH="$(CURDIR)/.bin" \
	GODEBUG=cgocheck=0 \
	"$(ENVOY_BIN)" -c .bin/envoy.yaml --component-log-level dynamic_modules:info

run-shared-address-upstream:
	mkdir -p .bin
	go run ./cmd/shared-address-upstream \
		-listen 127.0.0.1:18443 \
		-ca-out .bin/shared-address-ca.pem

run-shared-address-envoy: build shared-address-config download-shared-address-envoy
	ENVOY_DYNAMIC_MODULES_SEARCH_PATH="$(CURDIR)/.bin" \
	GODEBUG=cgocheck=0 \
	"$(SHARED_ADDRESS_ENVOY_BIN)" -c .bin/shared-address-envoy.yaml \
		--component-log-level dynamic_modules:info

test:
	go test ./...

request-example:
	curl -v -H 'x-target-host: example.com' http://127.0.0.1:10000/

request-iana:
	curl -v -H 'x-target-host: www.iana.org' http://127.0.0.1:10000/domains/reserved

request-shared-a:
	curl -sS -H 'x-target-host: service-a.test' http://127.0.0.1:10001/

request-shared-b:
	curl -sS -H 'x-target-host: service-b.test' http://127.0.0.1:10001/

check-shared-address:
	@for expected in service-a.test service-b.test service-a.test service-b.test; do \
		observed="$$(curl -sS -H "x-target-host: $$expected" http://127.0.0.1:10001/ | \
			awk -F= '/^sni=/{print $$2}')"; \
		echo "$$expected request observed SNI: $$observed"; \
		if [ "$$observed" != "$$expected" ]; then \
			echo "logical hosts sharing an address were not selected independently" >&2; \
			exit 1; \
		fi; \
	done; \
	echo "shared-address logical host selection succeeded"

clean:
	rm -rf .bin

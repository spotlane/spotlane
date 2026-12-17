IMAGE      ?= ubuntu24-full-x64
IMAGES     ?= ubuntu24-full-x64 ubuntu24-full-arm64
CLOUD      ?= aws
CLOUD_VARS ?= vars/cloud.pkrvars.hcl
PACKER     ?= packer
PYTHON     ?= python3
VERSION    ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
MANIFEST   ?= build/manifest.json
MANIFEST_FLAGS ?=

comma := ,
empty :=
space := $(empty) $(empty)

ARCH    = $(lastword $(subst -, ,$(IMAGE)))
GOARCH  = $(if $(filter x64,$(ARCH)),amd64,$(ARCH))
FAMILY  = $(if $(filter windows%,$(IMAGE)),windows,ubuntu)
GOOS    = $(if $(filter windows,$(FAMILY)),windows,linux)
BIN     = build/spotlane-$(GOOS)-$(GOARCH)$(if $(filter windows,$(GOOS)),.exe)
SHA256  := $(shell command -v sha256sum >/dev/null 2>&1 && echo sha256sum || echo "shasum -a 256")

SOURCE_aws   := amazon-ebs
SOURCE_gcp   := googlecompute
SOURCE_azure := azure-arm
CLOUDS = $(if $(filter all,$(CLOUD)),aws gcp azure,$(subst $(comma),$(space),$(CLOUD)))
ONLY   = -only=$(subst $(space),$(comma),$(strip $(foreach c,$(CLOUDS),*.$(SOURCE_$(c)).$(FAMILY))))

PACKER_VARS = -var-file=vars/$(IMAGE).pkrvars.hcl \
	$(if $(wildcard $(CLOUD_VARS)),-var-file=$(CLOUD_VARS)) \
	-var spotlane_binary=$(abspath $(BIN)) \
	-var manifest_path=$(abspath $(MANIFEST))

.PHONY: help binary init fmt fmt-check validate lint check build build-all images-yaml clean

help:
	@echo "make build IMAGE=ubuntu24-full-x64 CLOUD=aws|gcp|azure|all|aws,gcp"
	@echo "make build-all IMAGES='ubuntu24-full-x64 ubuntu24-full-arm64' CLOUD=all"
	@echo "make build IMAGE=ubuntu24-gpu-x64|windows25-full-x64 CLOUD=...   (opt-in: GPU build VM, Windows licence)"
	@echo "make images-yaml [MANIFEST_FLAGS='--azure-community-gallery <public name>']"
	@echo "make check   (packer fmt -check, packer validate -syntax-only, shellcheck)"

binary:
	@mkdir -p build
	$(MAKE) -C .. $(if $(filter windows,$(GOOS)),cross-windows,cross-$(GOARCH)) VERSION=$(VERSION)
	cp ../bin/$(notdir $(BIN)) $(BIN)
	$(SHA256) $(BIN) | cut -d' ' -f1 > $(BIN).sha256

init:
	$(PACKER) init packer

fmt:
	$(PACKER) fmt -recursive packer
	$(PACKER) fmt -recursive vars

fmt-check:
	$(PACKER) fmt -check -recursive packer
	$(PACKER) fmt -check -recursive vars

validate:
	@for img in $(sort $(IMAGES) ubuntu22-full-x64 ubuntu22-full-arm64 ubuntu24-gpu-x64 windows25-full-x64); do \
		$(PACKER) validate -syntax-only -var-file=vars/$$img.pkrvars.hcl \
			-var spotlane_binary=/dev/null \
			-var spotlane_sha256=0000000000000000000000000000000000000000000000000000000000000000 \
			packer || exit 1; \
	done

lint:
	shellcheck -x -s bash scripts/*.sh builder/run.sh tools/parse-powershell.sh
	tools/parse-powershell.sh scripts/windows/*.ps1 tools/boot-report.ps1
	$(PYTHON) -I -c "import ast, sys; ast.parse(open(sys.argv[1]).read())" tools/manifest2images.py

check: fmt-check validate lint

build: binary init
	$(PACKER) build $(ONLY) $(PACKER_VARS) -var spotlane_sha256=$$(cat $(BIN).sha256) packer

build-all:
	@for img in $(IMAGES); do $(MAKE) build IMAGE=$$img CLOUD=$(CLOUD) || exit 1; done

images-yaml:
	@$(PYTHON) -I tools/manifest2images.py $(MANIFEST_FLAGS) $(MANIFEST)

clean:
	rm -rf build

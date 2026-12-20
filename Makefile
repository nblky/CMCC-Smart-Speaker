BOARD ?= cmcc-s1
BOARDS := cmcc-s1 cmcc-sl1 cmcc-mini-s1i
JOBS ?= 8
PROFILE ?= dev
ifeq ($(PROFILE),dev)
OUT_BASE := out
else ifeq ($(PROFILE),stable)
OUT_BASE := out/stable
ifneq ($(filter radio-ram dvfs-ram ram-image buildroot-ram-image,$(MAKECMDGOALS)),)
$(error RAM diagnostics require PROFILE=dev)
endif
else
$(error PROFILE must be dev or stable)
endif
export PROFILE
.DEFAULT_GOAL := firmware

# Keep the existing Buildroot volume, install protocol and board sources for the renamed MINI.
ifeq ($(BOARD),mini-s1)
override BOARD := cmcc-mini-s1i
endif
ifneq ($(words $(BOARD)),1)
$(error Specify one BOARD or use firmware-all / release-all)
endif
ifeq ($(filter $(BOARDS),$(BOARD)),)
$(error Unknown BOARD=$(BOARD); choose $(BOARDS))
endif
BOARD_ID := $(if $(filter cmcc-mini-s1i,$(BOARD)),mini-s1,$(BOARD))
OUTPUT := $(OUT_BASE)/$(BOARD)
DOWNLOADS := $(CURDIR)/.cache/dl
BUILDER := cmcc-speaker-buildroot:local
KBUILDER := cmcc-speaker-kernel:local
KERNEL_DOCKERFILE := kernel
ROOTFS_PLATFORM := linux/arm64
# Do not mount the entire checkout: it also holds upgrade keys and factory dumps.
PROJECT_INPUTS := Config.in external.desc external.mk app boards configs package tools .cache/sources
PROJECT_MOUNT = $(foreach input,$(PROJECT_INPUTS) $(BOARD_INPUTS),-v "$(CURDIR)/$(input):/project/$(input):ro")
RTL_KERNEL_INPUTS := boards/common/kernel-profile.sh boards/common/install-rtl8723ds.sh \
	boards/common/rtl8723ds-address.patch boards/common/cmcc-radio.c boards/common/cmcc-radio.h \
	boards/common/rtl8723ds-overlay/lib/firmware/rtw88/rtw8723d_fw.bin tools/sources.lock
include boards/$(BOARD_ID)/firmware.mk

VERSION_BASE := $(shell cat VERSION)
FIRMWARE_VERSION ?= $(or $(BOARD_VERSION),$(if $(filter stable,$(PROFILE)),$(patsubst %-dev,%,$(VERSION_BASE)),$(VERSION_BASE)))
export FIRMWARE_VERSION
ifneq ($(shell printf '%s\n' '$(subst ','"'"',$(FIRMWARE_VERSION))' | LC_ALL=C grep -Ex '[a-zA-Z0-9][a-zA-Z0-9._+-]{0,63}' | wc -l | tr -d ' '),1)
$(error Invalid FIRMWARE_VERSION)
endif
RELEASE_DIR := $(OUTPUT)/release/$(FIRMWARE_VERSION)
TRANSITION_DIR := $(OUTPUT)/transition/$(FIRMWARE_VERSION)
TRANSITION_PACKAGE := $(TRANSITION_DIR)/$(BOARD)-from-legacy.tar.gz
LEGACY_KEY_DIR ?= $(CURDIR)/.cache/$(if $(filter cmcc-mini-s1i,$(BOARD)),cmcc-mini-s1,$(BOARD))-upgrade-key

.PHONY: list-boards firmware-all release-all firmware images release web-upgrade verify-package
.PHONY: kernel rootfs sources rootfs-builder kernel-builder defconfig transition transition-all transition-from-release
list-boards:
	@printf '%s\n' $(BOARDS)

firmware-all release-all transition-all:
	@set -e; for board in $(BOARDS); do $(MAKE) BOARD=$$board $(@:-all=); done

sources:
	./tools/fetch-sources.sh $(SOURCES)

defconfig:
	@sh tools/defconfig.sh "$(BOARD_ID)"

rootfs-builder:
	docker build --platform $(ROOTFS_PLATFORM) -t $(BUILDER) -f tools/docker/buildroot.Dockerfile tools/docker

kernel-builder:
	docker build --platform linux/arm64 -t $(KBUILDER) -f tools/docker/$(KERNEL_DOCKERFILE).Dockerfile tools/docker

rootfs: sources rootfs-builder
	mkdir -p "$(OUTPUT)/rootfs" "$(DOWNLOADS)"
	docker run --rm --platform $(ROOTFS_PLATFORM) -e FORCE_UNSAFE_CONFIGURE=1 -e JOBS="$(JOBS)" -e PROFILE \
		-e CMCC_KERNEL_DIR="/project/$(OUTPUT)/kernel" \
		-e FIRMWARE_VERSION -e CMCC_ROOTFS_IMAGES="/project/$(OUTPUT)/rootfs" \
		$(PROJECT_MOUNT) -v "$(CURDIR)/$(OUTPUT)/rootfs:/project/$(OUTPUT)/rootfs" \
		$(if $(filter cmcc-sl1,$(BOARD)),-v "$(CURDIR)/$(OUTPUT)/kernel:/project/$(OUTPUT)/kernel:ro") \
		-v $(BUILD_VOLUME):/build -v "$(DOWNLOADS):/downloads" \
		$(BUILDER) /project/tools/build-rootfs.sh $(BOARD_ID)

firmware: images

verify-package:
	cd app/webui && go run ./cmd/cmcc-upgrade $(VERIFY_COMMAND) "$(abspath $(WEB_PACKAGE))"

release: web-upgrade
	$(MAKE) BOARD=$(BOARD) verify-package
	mkdir -p "$(RELEASE_DIR)"
	cp "$(WEB_PACKAGE)" "$(RELEASE_DIR)/"
	cd "$(RELEASE_DIR)" && shasum -a 256 "$(notdir $(WEB_PACKAGE))" > SHA256SUMS

# Only this host-side target uses an existing, already trusted legacy key.
transition: release
	$(MAKE) BOARD=$(BOARD) transition-from-release

transition-from-release:
	cd "$(RELEASE_DIR)" && shasum -a 256 -c SHA256SUMS
	mkdir -p "$(TRANSITION_DIR)"
	cd app/webui && go run ./cmd/cmcc-transition "$(BOARD)" "$(FIRMWARE_VERSION)" "$(abspath $(LEGACY_KEY_DIR))" \
		"$(abspath $(RELEASE_DIR))/$(notdir $(WEB_PACKAGE))" "$(abspath $(TRANSITION_PACKAGE))"
	cd "$(TRANSITION_DIR)" && shasum -a 256 "$(notdir $(TRANSITION_PACKAGE))" > SHA256SUMS

ifeq ($(BOARD),cmcc-s1)
include services/cmcc-sserverd/targets.mk
endif

SL1_BOARD := boards/cmcc-sl1
BOARD_INPUTS := .cache/sl1-bsp .cache/cmcc-factory-wake
SL1_UBI_IMAGE := cmcc-speaker-sl1-ubi:local
SL1_KERNEL := $(OUTPUT)/kernel
SL1_BSP := .cache/sl1-bsp
BOARD_VERSION := $(SL1_VERSION)
BUILD_VOLUME := cmcc-speaker-sl1-arm64
SOURCES := buildroot arm-gnu-toolchain linux
WEB_PACKAGE := $(OUTPUT)/firmware/CMCC-SL1-ab-update.tar.gz
VERIFY_COMMAND := verify-sl1
.PHONY: sl1-ubi-builder sl1-check-inputs

sl1-check-inputs:
	cd $(SL1_BSP) && shasum -a 256 -c "$(CURDIR)/$(SL1_BOARD)/assets.sha256"
	cd .cache/cmcc-factory-wake && shasum -a 256 -c "$(CURDIR)/package/cmcc-factory-wake/assets.sha256"

kernel: $(SL1_KERNEL)/.built
$(SL1_KERNEL)/.built: boards/common/kernel-profile.sh $(SL1_BOARD)/linux/build.sh $(SL1_BOARD)/linux/base.config $(SL1_BOARD)/linux/buildroot.dtsi $(wildcard $(SL1_BOARD)/firmware/nand/*) $(SL1_BOARD)/mainline/mt8516-cmcc-sl1.dts tools/sources.lock tools/docker/kernel.Dockerfile | sources sl1-check-inputs kernel-builder
	mkdir -p "$(SL1_KERNEL)"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" -e PROFILE \
		$(PROJECT_MOUNT) -v "$(CURDIR)/$(SL1_KERNEL):/out" \
		$(KBUILDER) /project/$(SL1_BOARD)/linux/build.sh
	touch "$@"

# The root filesystem includes modules from this exact kernel build.
rootfs: kernel

sl1-ubi-builder:
	docker build --platform linux/arm64 -t $(SL1_UBI_IMAGE) -f $(SL1_BOARD)/userdata/Containerfile $(SL1_BOARD)/userdata

images: rootfs sl1-ubi-builder
	$(SL1_BOARD)/package.sh "$(OUTPUT)" "$(SL1_UBI_IMAGE)"

.PHONY: verify-firmware
verify-firmware: $(OUTPUT)/nandsim-Image sl1-ubi-builder
	$(SL1_BOARD)/verify-firmware.sh "$(OUTPUT)"

$(OUTPUT)/nandsim-Image: boards/common/kernel-profile.sh $(SL1_BOARD)/linux/build-simulator.sh $(SL1_BOARD)/linux/base.config tools/sources.lock | sources kernel-builder
	mkdir -p "$(OUTPUT)"
	docker run --rm --network none --platform linux/arm64 -e JOBS="$(JOBS)" -e PROFILE $(PROJECT_MOUNT) -v "$(CURDIR)/$(OUTPUT):/out" \
		$(KBUILDER) /project/$(SL1_BOARD)/linux/build-simulator.sh

web-upgrade: images
	cd app/webui && go run ./cmd/cmcc-upgrade pack-sl1 "$(FIRMWARE_VERSION)" \
		"$$(cat "$(CURDIR)/$(SL1_KERNEL)/kernel.release")" \
		"$(CURDIR)/$(OUTPUT)/rootfs/rootfs.squashfs" "$(CURDIR)/$(OUTPUT)/firmware/BOOTIMG2.itb" \
		"$(CURDIR)/$(WEB_PACKAGE)"

.PHONY: verify-ab
verify-ab: $(OUTPUT)/nandsim-Image sl1-ubi-builder
	$(SL1_BOARD)/verify-ab.sh "$(OUTPUT)"

.PHONY: verify-transition
verify-transition: $(OUTPUT)/nandsim-Image sl1-ubi-builder
	test -s "$(LEGACY_ROOTFS)"
	$(SL1_BOARD)/verify-ab.sh "$(OUTPUT)" "$(LEGACY_ROOTFS)" "$(TRANSITION_PACKAGE)"

# The standalone SL1 installer has its own v4 signature, independent of Web A/B v2.
SL1_INSTALLER ?= $(CURDIR)/../CMCC-SL1-Installer
.PHONY: first-install-from-release
first-install-from-release:
	cd "$(RELEASE_DIR)" && shasum -a 256 -c SHA256SUMS
	cd "$(TRANSITION_DIR)" && shasum -a 256 -c SHA256SUMS
	cmp "$(WEB_PACKAGE)" "$(RELEASE_DIR)/$(notdir $(WEB_PACKAGE))"
	python3 $(SL1_BOARD)/first-install.py "$(OUTPUT)" "$(FIRMWARE_VERSION)" "$(SL1_INSTALLER)" "$(LEGACY_KEY_DIR)"

SOURCES := buildroot linux arm-gnu-toolchain wireless-regdb aic8800
BOARD_INPUTS := .cache/cmcc-factory-wake
BUILD_VOLUME := cmcc-speaker-s1-arm64
WEB_PACKAGE := $(OUTPUT)/recovery-upgrade/CMCC-S1-web-upgrade.tar.gz
VERIFY_COMMAND := verify

kernel: $(OUTPUT)/kernel/Image.gz
$(OUTPUT)/kernel/Image.gz: boards/common/kernel-profile.sh tools/sources.lock $(wildcard boards/cmcc-s1/linux/*) tools/docker/kernel.Dockerfile | sources kernel-builder
	mkdir -p "$(OUTPUT)/kernel"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" -e PROFILE \
		$(PROJECT_MOUNT) -v "$(CURDIR)/$(OUTPUT)/kernel:/out" \
		$(KBUILDER) /project/boards/cmcc-s1/linux/build.sh

# The root filesystem includes AIC8800 modules from this exact kernel build.
rootfs: kernel

RADIO_OUTPUT := $(OUTPUT)/radio-ram
RADIO_ROOTFS ?= $(OUTPUT)/rootfs/rootfs.cpio.xz
.PHONY: radio-ram
radio-ram: sources kernel-builder
	test -s "$(RADIO_ROOTFS)"
	mkdir -p "$(RADIO_OUTPUT)"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" \
		$(PROJECT_MOUNT) -v "$(CURDIR)/$(RADIO_OUTPUT):/diag" \
		$(KBUILDER) /project/boards/cmcc-s1/linux/build.sh radio-ram
	python3 boards/cmcc-s1/make-images.py "$(RADIO_OUTPUT)" --ram-rootfs "$(RADIO_ROOTFS)"

DVFS_OUTPUT := $(OUTPUT)/dvfs-ram
DVFS_MHZ ?= 1296
DVFS_MV ?= 1050
DVFS_MHU_CPU ?=
.PHONY: dvfs-ram
dvfs-ram: sources kernel-builder
	test -n "$(STOCK_DIR)"
	mkdir -p "$(DVFS_OUTPUT)"
	python3 boards/cmcc-s1/dvfs/analyze.py "$(STOCK_DIR)/u-boot.bin.usb.tpl" "$(DVFS_OUTPUT)" --mhz "$(DVFS_MHZ)" --mv "$(DVFS_MV)"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" \
		$(PROJECT_MOUNT) -v "$(CURDIR)/$(DVFS_OUTPUT):/diag" \
		$(KBUILDER) /project/boards/cmcc-s1/linux/build.sh dvfs-ram
	python3 boards/cmcc-s1/dvfs/pack.py "$(DVFS_OUTPUT)" $(if $(DVFS_MHU_CPU),--mhu-cpu "$(DVFS_MHU_CPU)")

images: rootfs kernel
	python3 boards/$(BOARD)/make-images.py "$(OUTPUT)"

upgrade:
	test -n "$(STOCK_DIR)" && test -n "$(AML_PACKER)"
	python3 boards/$(BOARD)/make-images.py "$(OUTPUT)" --stock-dir "$(STOCK_DIR)"
	docker run --rm --platform linux/amd64 --network none -v "$(AML_PACKER):/packer:ro" \
		-v "$(CURDIR)/boards/$(BOARD)/aml-burn-linux-upgrade.conf:/image.cfg:ro" \
		-v "$(CURDIR)/$(OUTPUT):/out" --entrypoint /bin/sh debian:trixie-slim -ec \
		'/packer -r /image.cfg /out/payloads /out/CMCC-S1-buildroot-update.img && /packer -c /out/CMCC-S1-buildroot-update.img'
	cd "$(OUTPUT)" && shasum -a 256 CMCC-S1-buildroot-update.img > SHA256SUMS

RECOVERY_OUTPUT := $(OUTPUT)/recovery-upgrade

.PHONY: recovery-upgrade upgrade
web-upgrade: kernel rootfs
	mkdir -p "$(RECOVERY_OUTPUT)"
	cd app/webui && go build -o "$(CURDIR)/$(RECOVERY_OUTPUT)/cmcc-upgrade" ./cmd/cmcc-upgrade
	cd app/webui && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" \
		-o "$(CURDIR)/$(RECOVERY_OUTPUT)/cmcc-upgrade-arm64" ./cmd/cmcc-upgrade
	docker run --rm --platform linux/arm64 --network none $(PROJECT_MOUNT) \
		-v $(BUILD_VOLUME):/build:ro -v "$(CURDIR)/$(RECOVERY_OUTPUT):/out" \
		$(BUILDER) /project/boards/common/make-initramfs.sh /out/recovery.cpio.gz
	python3 boards/$(BOARD)/recovery/make-images.py "$(OUTPUT)/kernel" "$(RECOVERY_OUTPUT)" "$$($(RECOVERY_OUTPUT)/cmcc-upgrade label)"
	"$(RECOVERY_OUTPUT)/cmcc-upgrade" pack "$(FIRMWARE_VERSION)" "$$(cat $(OUTPUT)/kernel/kernel.release)" \
		"$(OUTPUT)/rootfs/rootfs.ubifs" "$(RECOVERY_OUTPUT)/boot.img" "$(WEB_PACKAGE)"

recovery-upgrade: web-upgrade
	test -n "$(STOCK_DIR)" && test -n "$(AML_PACKER)"
	mkdir -p "$(RECOVERY_OUTPUT)/payloads"
	cp "$(OUTPUT)/rootfs/rootfs.ubi" "$(RECOVERY_OUTPUT)/payloads/system.ubi"
	cp "$(RECOVERY_OUTPUT)/boot.img" "$(RECOVERY_OUTPUT)/linux.dtb" "$(RECOVERY_OUTPUT)/recovery.img" \
		boards/$(BOARD)/platform.conf "$(RECOVERY_OUTPUT)/payloads/"
	cp "$(STOCK_DIR)/u-boot.bin.usb.bl2" "$(STOCK_DIR)/u-boot.bin.usb.tpl" "$(STOCK_DIR)/boot-multidtb.img" \
		"$(RECOVERY_OUTPUT)/payloads/"
	docker run --rm --platform linux/amd64 --network none -v "$(abspath $(AML_PACKER)):/packer:ro" \
		-v "$(CURDIR)/boards/$(BOARD)/recovery/aml-burn.conf:/image.cfg:ro" \
		-v "$(CURDIR)/$(RECOVERY_OUTPUT):/out" --entrypoint /bin/sh debian:trixie-slim -ec \
		'/packer -r /image.cfg /out/payloads /out/CMCC-S1-recovery-install.img && /packer -c /out/CMCC-S1-recovery-install.img'
	cd "$(RECOVERY_OUTPUT)" && shasum -a 256 CMCC-S1-recovery-install.img CMCC-S1-web-upgrade.tar.gz > SHA256SUMS

# Only for a speaker that has already booted the transition web package.
.PHONY: transition-recovery
transition-recovery:
	test -n "$(STOCK_DIR)" && test -n "$(AML_PACKER)"
	test -s "$(RECOVERY_OUTPUT)/recovery.img"
	cd "$(RELEASE_DIR)" && shasum -a 256 -c SHA256SUMS
	cmp "$(WEB_PACKAGE)" "$(RELEASE_DIR)/$(notdir $(WEB_PACKAGE))"
	python3 boards/cmcc-s1/recovery/check-recovery.py "$(RECOVERY_OUTPUT)/recovery.img" "$$($(RECOVERY_OUTPUT)/cmcc-upgrade label)"
	mkdir -p "$(TRANSITION_DIR)/usb/payloads"
	cp "$(STOCK_DIR)/u-boot.bin.usb.bl2" "$(STOCK_DIR)/u-boot.bin.usb.tpl" "$(STOCK_DIR)/boot-multidtb.img" \
		"$(RECOVERY_OUTPUT)/recovery.img" boards/$(BOARD)/platform.conf "$(TRANSITION_DIR)/usb/payloads/"
	docker run --rm --platform linux/amd64 --network none -v "$(abspath $(AML_PACKER)):/packer:ro" \
		-v "$(CURDIR)/boards/$(BOARD)/recovery/aml-recovery-only.conf:/image.cfg:ro" \
		-v "$(CURDIR)/$(TRANSITION_DIR)/usb:/out" --entrypoint /bin/sh debian:trixie-slim -ec \
		'/packer -r /image.cfg /out/payloads /out/CMCC-S1-recovery-only.img && /packer -c /out/CMCC-S1-recovery-only.img'
	cd "$(TRANSITION_DIR)/usb" && shasum -a 256 CMCC-S1-recovery-only.img > SHA256SUMS

# Only the matched first-install kit writes TPL. A Web update never touches it.
.PHONY: first-install-from-release
first-install-from-release:
	test -n "$(STOCK_DIR)" && test -s "$(AML_PACKER)" && test -s "$(S1_TPL_BACKUP)"
	cd "$(RELEASE_DIR)" && shasum -a 256 -c SHA256SUMS
	cmp "$(WEB_PACKAGE)" "$(RELEASE_DIR)/$(notdir $(WEB_PACKAGE))"
	python3 boards/cmcc-s1/recovery/check-recovery.py "$(RECOVERY_OUTPUT)/recovery.img" "$$($(RECOVERY_OUTPUT)/cmcc-upgrade label)"
	mkdir -p "$(OUTPUT)/bl301"
	docker run --rm --platform linux/arm64 --network none -v "$(CURDIR)/boards/cmcc-s1/bootloader/bl301:/src:ro" \
		-v "$(CURDIR)/$(OUTPUT)/bl301:/out" $(BUILDER) sh /src/build.sh /out
	python3 boards/cmcc-s1/dvfs/first-install.py "$(OUTPUT)" "$(STOCK_DIR)" "$(S1_TPL_BACKUP)" "$(OUTPUT)/bl301/dvfs.bin" "$(AML_PACKER)" "$(FIRMWARE_VERSION)"

# Deliberately separate from images, release, transition and all USB targets.
S1_MIGRATION := $(OUTPUT)/migration
.PHONY: migration-kernel
migration-kernel: $(S1_MIGRATION)/kernel/Image.gz
$(S1_MIGRATION)/kernel/Image.gz: boards/common/kernel-profile.sh tools/sources.lock $(wildcard boards/cmcc-s1/linux/*) boards/cmcc-s1/migration/recovery-window.h boards/cmcc-s1/migration/ofpart.patch tools/docker/kernel.Dockerfile | sources kernel-builder
	mkdir -p "$(@D)"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" -e PROFILE \
		$(PROJECT_MOUNT) -v "$(CURDIR)/$(@D):/out" \
		$(KBUILDER) /project/boards/cmcc-s1/linux/build.sh migration

.PHONY: migration migration-from-release
migration: release
	$(MAKE) BOARD=cmcc-s1 migration-from-release

migration-from-release: migration-kernel
	cd "$(RELEASE_DIR)" && shasum -a 256 -c SHA256SUMS
	python3 boards/cmcc-s1/migration/build.py "$(OUTPUT)" "$(FIRMWARE_VERSION)" "$(LEGACY_KEY_DIR)" "$(BUILD_VOLUME)" "$(BUILDER)"

BOARD ?= cmcc-s1
JOBS ?= 8
OUTPUT := out/$(BOARD)
BUILDER := cmcc-speaker-buildroot:local
KBUILDER := cmcc-speaker-kernel:local
DOWNLOADS := $(CURDIR)/.cache/dl
.DEFAULT_GOAL := firmware

ifeq ($(BOARD),mini-s1)
include boards/mini-s1/firmware.mk
else ifeq ($(BOARD),cmcc-sl1)
include boards/cmcc-sl1/firmware.mk
else
ifneq ($(strip $(CMCC_S1_KEY_DIR)),)
RECOVERY_KEY_MOUNT := -v "$(abspath $(CMCC_S1_KEY_DIR))/public:/cmcc-s1-upgrade.pub:ro"
endif

ifneq ($(BOARD),cmcc-s1)
$(error No Buildroot configuration for $(BOARD))
endif

.PHONY: firmware sources rootfs kernel images upgrade rootfs-builder kernel-builder
firmware: images

sources:
	./tools/fetch-sources.sh

rootfs-builder:
	docker build --platform linux/arm64 -t $(BUILDER) -f tools/docker/buildroot.Dockerfile tools/docker

kernel-builder:
	docker build --platform linux/arm64 -t $(KBUILDER) -f tools/docker/kernel.Dockerfile tools/docker

rootfs: sources rootfs-builder
	mkdir -p "$(OUTPUT)" "$(DOWNLOADS)"
	docker run --rm --platform linux/arm64 -e FORCE_UNSAFE_CONFIGURE=1 -e JOBS="$(JOBS)" \
		-v "$(CURDIR):/project" -v cmcc-speaker-s1-arm64:/build -v "$(DOWNLOADS):/downloads" $(RECOVERY_KEY_MOUNT) \
		$(BUILDER) /project/tools/build-rootfs.sh

kernel: sources kernel-builder
	mkdir -p "$(OUTPUT)"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" \
		-v "$(CURDIR):/project" $(KBUILDER) /project/boards/cmcc-s1/linux/build.sh

RADIO_OUTPUT := $(OUTPUT)/radio-ram
RADIO_ROOTFS ?= $(OUTPUT)/rootfs/rootfs.cpio.xz
.PHONY: radio-ram
radio-ram: sources kernel-builder
	test -s "$(RADIO_ROOTFS)"
	mkdir -p "$(RADIO_OUTPUT)"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" \
		-v "$(CURDIR):/project:ro" -v "$(CURDIR)/$(RADIO_OUTPUT):/diag" \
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
		-v "$(CURDIR):/project:ro" -v "$(CURDIR)/$(DVFS_OUTPUT):/diag" \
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

.PHONY: recovery-key recovery-upgrade
recovery-key:
	test -n "$(CMCC_S1_KEY_DIR)"
	cd app/webui && go run ./cmd/cmcc-s1-upgrade keygen "$(abspath $(CMCC_S1_KEY_DIR))"

# Uses the kernel and the rootfs built with the matching CMCC_S1_KEY_DIR.
recovery-upgrade:
	test -n "$(CMCC_S1_KEY_DIR)" && test -n "$(STOCK_DIR)" && test -n "$(AML_PACKER)"
	test -n "$(FIRMWARE_VERSION)" && test -n "$(KERNEL_RELEASE)"
	mkdir -p "$(RECOVERY_OUTPUT)"
	cd app/webui && go build -o "$(CURDIR)/$(RECOVERY_OUTPUT)/cmcc-s1-upgrade" ./cmd/cmcc-s1-upgrade
	cd app/webui && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" \
		-o "$(CURDIR)/$(RECOVERY_OUTPUT)/cmcc-s1-upgrade-arm64" ./cmd/cmcc-s1-upgrade
	docker run --rm --platform linux/arm64 --network none -v "$(CURDIR):/project" \
		-v cmcc-speaker-s1-arm64:/build $(RECOVERY_KEY_MOUNT) \
		-v "$(CURDIR)/$(RECOVERY_OUTPUT)/cmcc-s1-upgrade-arm64:/build/cmcc-s1-upgrade:ro" \
		$(BUILDER) /project/boards/$(BOARD)/recovery/make-initramfs.sh "/project/$(RECOVERY_OUTPUT)/recovery.cpio.gz"
	python3 boards/$(BOARD)/recovery/make-images.py "$(OUTPUT)/kernel" "$(RECOVERY_OUTPUT)" "$(CMCC_S1_KEY_DIR)/public"
	"$(RECOVERY_OUTPUT)/cmcc-s1-upgrade" pack "$(CMCC_S1_KEY_DIR)" "$(FIRMWARE_VERSION)" "$(KERNEL_RELEASE)" \
		"$(OUTPUT)/rootfs/rootfs.ubifs" "$(RECOVERY_OUTPUT)/boot.img" "$(RECOVERY_OUTPUT)/CMCC-S1-web-upgrade.tar.gz"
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
endif

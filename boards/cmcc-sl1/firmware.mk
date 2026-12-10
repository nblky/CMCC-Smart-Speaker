SL1_BOARD := boards/cmcc-sl1
SL1_UBI_IMAGE := cmcc-speaker-sl1-ubi:local
SL1_KERNEL := $(OUTPUT)/kernel
SL1_BSP := .cache/sl1-bsp
SL1_KEY_DIR ?= $(CURDIR)/.cache/cmcc-sl1-upgrade-key
SL1_VERSION ?= $(shell git describe --always --dirty)
SL1_PUBLIC_KEY := $(abspath $(SL1_KEY_DIR))/public
.PHONY: firmware images sources rootfs-builder kernel-builder sl1-ubi-builder rootfs kernel sl1-check-inputs
firmware: images

sources:
	./tools/fetch-sources.sh buildroot arm-gnu-toolchain linux

sl1-check-inputs:
	cd $(SL1_BSP) && shasum -a 256 -c "$(CURDIR)/$(SL1_BOARD)/assets.sha256"
	cd .cache/cmcc-factory-wake && shasum -a 256 -c "$(CURDIR)/package/cmcc-factory-wake/assets.sha256"

rootfs-builder:
	docker build --platform linux/arm64 -t $(BUILDER) -f tools/docker/buildroot.Dockerfile tools/docker

kernel-builder:
	docker build --platform linux/arm64 -t $(KBUILDER) -f tools/docker/kernel.Dockerfile tools/docker

kernel: $(SL1_KERNEL)/.built
$(SL1_KERNEL)/.built: $(SL1_BOARD)/linux/build.sh $(SL1_BOARD)/linux/base.config $(SL1_BOARD)/linux/buildroot.dtsi $(wildcard $(SL1_BOARD)/firmware/nand/*) $(SL1_BOARD)/mainline/mt8516-cmcc-sl1.dts tools/sources.lock tools/docker/kernel.Dockerfile | sources sl1-check-inputs kernel-builder
	mkdir -p "$(SL1_KERNEL)"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" -v "$(CURDIR):/project" \
		$(KBUILDER) /project/$(SL1_BOARD)/linux/build.sh
	touch "$@"

rootfs: kernel rootfs-builder $(SL1_PUBLIC_KEY)
	mkdir -p "$(OUTPUT)" "$(DOWNLOADS)"
	docker run --rm --platform linux/arm64 -e FORCE_UNSAFE_CONFIGURE=1 -e JOBS="$(JOBS)" \
		-v "$(CURDIR):/project" -v "$(SL1_PUBLIC_KEY):/sl1-release.pub:ro" -e SL1_VERSION="$(SL1_VERSION)" -v cmcc-speaker-sl1-arm64:/build -v "$(DOWNLOADS):/downloads" \
		$(BUILDER) /project/tools/build-rootfs.sh cmcc-sl1

sl1-ubi-builder:
	docker build --platform linux/arm64 -t $(SL1_UBI_IMAGE) -f $(SL1_BOARD)/userdata/Containerfile $(SL1_BOARD)/userdata

images: rootfs sl1-ubi-builder
	$(SL1_BOARD)/package.sh "$(OUTPUT)" "$(SL1_UBI_IMAGE)"

.PHONY: verify-firmware
verify-firmware: $(OUTPUT)/nandsim-Image flash-tools sl1-ubi-builder
	$(SL1_BOARD)/verify-firmware.sh

$(OUTPUT)/nandsim-Image: $(SL1_BOARD)/linux/build-simulator.sh $(SL1_BOARD)/linux/base.config tools/sources.lock | sources kernel-builder
	docker run --rm --network none --platform linux/arm64 -e JOBS="$(JOBS)" -v "$(CURDIR):/project" \
		$(KBUILDER) /project/$(SL1_BOARD)/linux/build-simulator.sh

SL1_UBOOT_IMAGE := cmcc-speaker-sl1-uboot:2026.01
SL1_TOOLS_LOCK := $(SL1_BOARD)/bootloader/sources.lock
SL1_UBOOT_ARCHIVE := $(shell awk '$$2 ~ /^u-boot-/ {print $$2}' $(SL1_TOOLS_LOCK))

.PHONY: bootloader sl1-bootloader-sources sl1-bootloader-builder verify-bootloader
sl1-bootloader-sources:
	SOURCES_LOCK="$(SL1_TOOLS_LOCK)" ./tools/fetch-sources.sh u-boot

sl1-bootloader-builder:
	docker build --platform linux/arm64 -t $(SL1_UBOOT_IMAGE) $(SL1_BOARD)/bootloader

bootloader bootloader-ab: sl1-bootloader-sources sl1-bootloader-builder
	mkdir -p "$(OUTPUT)/$@"
	docker run --rm --platform linux/arm64 --network none -e CMCC_SL1_AB=$(if $(filter bootloader-ab,$@),1,0) -e JOBS="$(JOBS)" \
		-v "$(CURDIR)/.cache/sources/$(SL1_UBOOT_ARCHIVE):/source.tar.gz:ro" \
		-v "$(CURDIR)/$(SL1_BOARD):/project:ro" -v "$(CURDIR)/$(OUTPUT)/$@:/out" \
		$(SL1_UBOOT_IMAGE) sh /project/bootloader/build.sh

verify-bootloader:
	cd "$(OUTPUT)/bootloader" && shasum -a 256 -c "$(CURDIR)/$(SL1_BOARD)/bootloader/cold-boot.sha256"

SL1_MTD_ARCHIVE := $(shell awk '$$2 ~ /^mtd-utils-/ {print $$2}' $(SL1_TOOLS_LOCK))
.PHONY: flash-tools sl1-mtd-sources
sl1-mtd-sources:
	SOURCES_LOCK="$(SL1_TOOLS_LOCK)" ./tools/fetch-sources.sh mtd-utils

flash-tools: sl1-mtd-sources sl1-bootloader-builder
	mkdir -p "$(OUTPUT)/tools"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" \
		-v "$(CURDIR)/.cache/sources/$(SL1_MTD_ARCHIVE):/mtd-utils.tar.bz2:ro" \
		-v "$(CURDIR)/$(SL1_BOARD)/tools:/tools:ro" -v "$(CURDIR)/$(OUTPUT)/tools:/out" \
		$(SL1_UBOOT_IMAGE) sh /tools/build-flash-tools.sh

.PHONY: bootloader-ab

# The private signing key stays on the host.
$(SL1_PUBLIC_KEY):
	mkdir -p "$(dir $(abspath $(SL1_KEY_DIR)))"
	cd app/webui && go run ./cmd/cmcc-s1-upgrade keygen "$(abspath $(SL1_KEY_DIR))"

.PHONY: web-upgrade
web-upgrade: images
	cd app/webui && go run ./cmd/cmcc-s1-upgrade pack-sl1 "$(abspath $(SL1_KEY_DIR))" "$(SL1_VERSION)" \
		"$$(cat "$(CURDIR)/$(SL1_KERNEL)/kernel.release")" \
		"$(CURDIR)/$(OUTPUT)/rootfs/rootfs.squashfs" "$(CURDIR)/$(OUTPUT)/firmware/BOOTIMG2.itb" \
		"$(CURDIR)/$(OUTPUT)/firmware/CMCC-SL1-ab-update.tar.gz"

.PHONY: verify-ab
verify-ab: $(OUTPUT)/nandsim-Image flash-tools sl1-ubi-builder
	docker run --rm --network none --platform linux/arm64 -v "$(CURDIR)/$(SL1_BOARD):/board:ro" -v "$(CURDIR)/$(SL1_KERNEL):/kernel:ro" \
		$(SL1_UBOOT_IMAGE) sh -ec 'cc -o /tmp/sl1-ab /board/bootloader/test-ab.c -lfdt -lz && /tmp/sl1-ab /kernel/mt8516-cmcc-sl1.dtb'
	$(SL1_BOARD)/verify-ab.sh

.PHONY: host-flasher
host-flasher: $(SL1_PUBLIC_KEY)
	mkdir -p "$(OUTPUT)/host-flasher"
	cd tools/sl1-flash && set -eu; key=$$(od -An -v -tx1 "$(SL1_PUBLIC_KEY)" | tr -d " \n"); for os in darwin linux windows; do \
		for arch in amd64 arm64; do \
			suffix=; if [ "$$os" = windows ]; then suffix=.exe; fi; \
			CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags="-s -w -X main.factoryKey=$$key" -o "$(CURDIR)/$(OUTPUT)/host-flasher/sl1-flash-$$os-$$arch$$suffix" .; \
		done; \
	done
	cd "$(OUTPUT)/host-flasher" && shasum -a 256 sl1-flash-* > SHA256SUMS

.PHONY: host-flasher-kit
# Package the already signed release selected by the firmware builder.
host-flasher-kit: host-flasher
	python3 tools/sl1-flash/package-kit.py "$(OUTPUT)"

.PHONY: factory-kit
# Package the selected signed firmware and the matching cold-boot and reader builds.
factory-kit: host-flasher $(OUTPUT)/factory/reader.bin
	python3 $(SL1_BOARD)/factory/package.py "$(OUTPUT)" "$(SL1_KEY_DIR)"
	python3 tools/sl1-flash/package-kit.py "$(OUTPUT)" factory

$(OUTPUT)/factory/reader.bin: $(wildcard $(SL1_BOARD)/factory/reader/*) | sl1-bootloader-builder
	mkdir -p "$(dir $@)"
	docker run --rm --network none --platform linux/arm64 -v "$(CURDIR)/$(SL1_BOARD)/factory/reader:/src:ro" \
		-v "$(CURDIR)/$(OUTPUT)/factory:/out" $(SL1_UBOOT_IMAGE) sh -ec \
		'gcc -Os -ffreestanding -fno-stack-protector -fno-pie -mgeneral-regs-only -nostdlib -static -Wl,--build-id=none,-T,/src/linker.ld -o /tmp/reader /src/start.S /src/nand_reader.c && objcopy -O binary /tmp/reader /out/reader.bin'

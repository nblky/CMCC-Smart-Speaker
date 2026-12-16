MINIS1_BOARD := boards/mini-s1
BOARD_INPUTS := .cache/mini-s1-wake
KBUILDER := cmcc-speaker-minis1-kernel:local
KERNEL_DOCKERFILE := mips-kernel
BUILDER := cmcc-speaker-minis1-buildroot:local
ROOTFS_PLATFORM := linux/amd64
BUILD_VOLUME := cmcc-speaker-minis1-buildroot
BOARD_VERSION := $(MINIS1_VERSION)
WEB_PACKAGE := $(OUTPUT)/nand-candidate/CMCC-MINI-S1I-web-upgrade.tar.gz
VERIFY_COMMAND := verify-mini-s1
MINIS1_RECOVERY := $(OUTPUT)/recovery
SOURCES := linux buildroot rtl8723ds-bt

.PHONY: ram-image buildroot-ram-image nand-kernel nand-images
kernel: nand-kernel
images: nand-images

.PHONY: factory-wake
factory-wake: kernel-builder
	mkdir -p "$(OUTPUT)/rootfs"
	docker run --rm --platform linux/arm64 --network none $(PROJECT_MOUNT) \
		-v "$(CURDIR)/$(OUTPUT)/rootfs:/out" $(KBUILDER) /project/$(MINIS1_BOARD)/wake/build.sh

rootfs: factory-wake

ram-image: sources kernel-builder
	SOURCES_LOCK="$(MINIS1_BOARD)/busybox.lock" ./tools/fetch-sources.sh busybox
	mkdir -p "$(OUTPUT)/ram"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" \
		$(PROJECT_MOUNT) -v "$(CURDIR)/$(OUTPUT)/ram:/out" \
		$(KBUILDER) /project/$(MINIS1_BOARD)/linux/build-ram.sh

buildroot-ram-image: rootfs sources kernel-builder
	mkdir -p "$(OUTPUT)/ram-buildroot"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" \
		$(PROJECT_MOUNT) -v "$(CURDIR)/$(OUTPUT)/ram-buildroot:/out" -v "$(CURDIR)/$(OUTPUT)/rootfs:/project/$(OUTPUT)/rootfs:ro" \
		$(KBUILDER) /project/$(MINIS1_BOARD)/linux/build-ram.sh \
		/project/$(OUTPUT)/rootfs/rootfs.cpio

nand-kernel: $(OUTPUT)/nand-candidate/minis1-nand.uImage
$(OUTPUT)/nand-candidate/minis1-nand.uImage: $(RTL_KERNEL_INPUTS) $(wildcard $(MINIS1_BOARD)/linux/*) $(MINIS1_BOARD)/install-rootfs.sh $(MINIS1_BOARD)/rtl8723ds_config.bin tools/docker/mips-kernel.Dockerfile | sources kernel-builder
	mkdir -p "$(OUTPUT)/nand-candidate"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" -e PROFILE \
		$(PROJECT_MOUNT) -v "$(CURDIR)/$(OUTPUT)/nand-candidate:/out" \
		$(KBUILDER) /project/$(MINIS1_BOARD)/linux/build-ram.sh --nand-kernel

nand-images: rootfs nand-kernel
	cp "$(OUTPUT)/rootfs/rootfs.ubifs" "$(OUTPUT)/nand-candidate/system.ubifs"
	cd "$(OUTPUT)/nand-candidate" && shasum -a 256 minis1-nand.uImage system.ubifs > SHA256SUMS

.PHONY: recovery-image web-upgrade
recovery-image: rootfs sources kernel-builder
	mkdir -p "$(MINIS1_RECOVERY)"
	cd app/webui && GOOS=linux GOARCH=mipsle GOMIPS=softfloat CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" \
		-o "$(CURDIR)/$(MINIS1_RECOVERY)/cmcc-upgrade" ./cmd/cmcc-upgrade
	docker run --rm --platform linux/amd64 --network none \
		$(PROJECT_MOUNT) -v $(BUILD_VOLUME):/build:ro \
		-v "$(CURDIR)/$(MINIS1_RECOVERY):/out" \
		$(BUILDER) /project/boards/common/make-initramfs.sh /out/recovery.cpio.gz mini-s1
	label=$$(cd app/webui && go run ./cmd/cmcc-upgrade label-mini-s1) && \
		docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" \
		$(PROJECT_MOUNT) -v "$(CURDIR)/$(MINIS1_RECOVERY):/out" \
		$(KBUILDER) /project/$(MINIS1_BOARD)/linux/build-ram.sh --recovery /out/recovery.cpio.gz "$$label"

web-upgrade: nand-images recovery-image
	cd app/webui && go run ./cmd/cmcc-upgrade pack-mini-s1 "$(FIRMWARE_VERSION)" \
		"$$(cat "$(CURDIR)/$(OUTPUT)/nand-candidate/kernel.release")" \
		"$(CURDIR)/$(OUTPUT)/nand-candidate/system.ubifs" "$(CURDIR)/$(OUTPUT)/nand-candidate/minis1-nand.uImage" \
		"$(CURDIR)/$(WEB_PACKAGE)"

MINIS1_INSTALLER := $(OUTPUT)/installer
MINIS1_INSTALL_RECOVERY ?= $(MINIS1_RECOVERY)/minis1-recovery.uImage
MINIS1_INSTALL_PACKAGE ?= $(WEB_PACKAGE)
MINIS1_STOCK_UBOOT ?=
MINIS1_LLVM_BIN ?= /opt/homebrew/opt/llvm/bin

.PHONY: installer-image first-install-tool
installer-image: sources kernel-builder rootfs-builder
	test -s "$(MINIS1_INSTALL_RECOVERY)"
	mkdir -p "$(MINIS1_INSTALLER)"
	cd app/webui && GOOS=linux GOARCH=mipsle GOMIPS=softfloat CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" \
		-o "$(CURDIR)/$(MINIS1_INSTALLER)/cmcc-upgrade" ./cmd/cmcc-upgrade
	docker run --rm --platform linux/amd64 --network none \
		$(PROJECT_MOUNT) -v $(BUILD_VOLUME):/build:ro \
		-v "$(CURDIR)/$(MINIS1_INSTALLER):/out" \
		-v "$(abspath $(MINIS1_INSTALL_RECOVERY)):/recovery.uImage:ro" \
		$(BUILDER) /project/boards/common/make-initramfs.sh /out/installer.cpio.gz mini-s1 /recovery.uImage
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" \
		$(PROJECT_MOUNT) -v "$(CURDIR)/$(MINIS1_INSTALLER):/out" \
		$(KBUILDER) /project/$(MINIS1_BOARD)/linux/build-ram.sh --installer /out/installer.cpio.gz first-install

first-install-tool: installer-image
	test -s "$(MINIS1_STOCK_UBOOT)"
	cd app/webui && go run ./cmd/cmcc-upgrade verify-mini-s1 "$(abspath $(MINIS1_INSTALL_PACKAGE))"
	python3 $(MINIS1_BOARD)/installer/bundle.py "$(MINIS1_INSTALLER)" "$(MINIS1_STOCK_UBOOT)" \
		"$(MINIS1_LLVM_BIN)" "$(MINIS1_INSTALL_PACKAGE)" "$(MINIS1_INSTALL_RECOVERY)"

MINIS1_WINDOWS := $(OUTPUT)/installer-windows
MINIS1_WINDOWS_DEPS ?= $(CURDIR)/.cache/mini-s1-windows

# Both desktop tools now use exactly the same NCM RAM image and Recovery.
.PHONY: windows-installer-image first-install-tool-windows
windows-installer-image: installer-image
	mkdir -p "$(MINIS1_WINDOWS)"
	cp "$(MINIS1_INSTALLER)/installer.cpio.gz" "$(MINIS1_INSTALLER)/minis1-installer.bin" "$(MINIS1_WINDOWS)/"

first-install-tool-windows: windows-installer-image
	test -s "$(MINIS1_STOCK_UBOOT)"
	sh $(MINIS1_BOARD)/installer/fetch-windows-deps.sh "$(MINIS1_WINDOWS_DEPS)"
	cd app/webui && go run ./cmd/cmcc-upgrade verify-mini-s1 "$(abspath $(MINIS1_INSTALL_PACKAGE))"
	python3 $(MINIS1_BOARD)/installer/bundle.py "$(MINIS1_WINDOWS)" "$(MINIS1_STOCK_UBOOT)" \
		"$(MINIS1_LLVM_BIN)" "$(MINIS1_INSTALL_PACKAGE)" "$(MINIS1_INSTALL_RECOVERY)" \
		--windows-deps "$(MINIS1_WINDOWS_DEPS)"

.PHONY: transition-recovery
transition-recovery: installer-image
	test -s "$(MINIS1_STOCK_UBOOT)"
	cd "$(RELEASE_DIR)" && shasum -a 256 -c SHA256SUMS
	cmp "$(MINIS1_INSTALL_PACKAGE)" "$(RELEASE_DIR)/$(notdir $(WEB_PACKAGE))"
	cd app/webui && go run ./cmd/cmcc-upgrade verify-mini-s1 "$(abspath $(MINIS1_INSTALL_PACKAGE))"
	sh $(MINIS1_BOARD)/installer/fetch-windows-deps.sh "$(MINIS1_WINDOWS_DEPS)"
	python3 $(MINIS1_BOARD)/installer/bundle.py "$(MINIS1_INSTALLER)" "$(MINIS1_STOCK_UBOOT)" \
		"$(MINIS1_LLVM_BIN)" "$(MINIS1_INSTALL_PACKAGE)" "$(MINIS1_INSTALL_RECOVERY)" --transition-dir "$(TRANSITION_DIR)/usb"
	python3 $(MINIS1_BOARD)/installer/bundle.py "$(MINIS1_INSTALLER)" "$(MINIS1_STOCK_UBOOT)" \
		"$(MINIS1_LLVM_BIN)" "$(MINIS1_INSTALL_PACKAGE)" "$(MINIS1_INSTALL_RECOVERY)" --transition-dir "$(TRANSITION_DIR)/usb" \
		--windows-deps "$(MINIS1_WINDOWS_DEPS)"
	cd "$(TRANSITION_DIR)/usb" && shasum -a 256 CMCC-MINI-S1I-Recovery-Only*.zip > SHA256SUMS

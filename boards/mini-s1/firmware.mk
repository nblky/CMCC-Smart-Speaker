MINIS1_BOARD := boards/mini-s1
MINIS1_KBUILDER := cmcc-speaker-minis1-kernel:local
MINIS1_BRBUILDER := cmcc-speaker-minis1-buildroot:local
MINIS1_KEY_DIR ?= $(CURDIR)/.cache/cmcc-mini-s1-upgrade-key
MINIS1_PUBLIC_KEY := $(abspath $(MINIS1_KEY_DIR))/public
MINIS1_VERSION ?= $(shell git describe --always --dirty)
MINIS1_RECOVERY := $(OUTPUT)/recovery

.DEFAULT_GOAL := ram-image

.PHONY: sources radio-sources kernel-builder ram-image rootfs-builder rootfs buildroot-ram-image nand-kernel nand-images
sources:
	./tools/fetch-sources.sh linux
	SOURCES_LOCK="$(MINIS1_BOARD)/busybox.lock" ./tools/fetch-sources.sh busybox

radio-sources:
	./tools/fetch-sources.sh rtl8723ds-bt

kernel-builder:
	docker build --platform linux/arm64 -t $(MINIS1_KBUILDER) -f tools/docker/mips-kernel.Dockerfile tools/docker

rootfs-builder:
	docker build --platform linux/amd64 -t $(MINIS1_BRBUILDER) -f tools/docker/buildroot.Dockerfile tools/docker

$(MINIS1_PUBLIC_KEY):
	mkdir -p "$(dir $(abspath $(MINIS1_KEY_DIR)))"
	cd app/webui && go run ./cmd/cmcc-s1-upgrade keygen "$(abspath $(MINIS1_KEY_DIR))"

.PHONY: factory-wake
factory-wake: kernel-builder
	mkdir -p "$(OUTPUT)/rootfs"
	docker run --rm --platform linux/arm64 --network none -v "$(CURDIR):/project:ro" \
		-v "$(CURDIR)/$(OUTPUT)/rootfs:/out" $(MINIS1_KBUILDER) /project/$(MINIS1_BOARD)/wake/build.sh

rootfs: rootfs-builder radio-sources factory-wake $(MINIS1_PUBLIC_KEY)
	./tools/fetch-sources.sh buildroot
	mkdir -p "$(OUTPUT)/rootfs" "$(DOWNLOADS)"
	docker run --rm --platform linux/amd64 -e FORCE_UNSAFE_CONFIGURE=1 -e JOBS="$(JOBS)" \
		-e CMCC_ROOTFS_IMAGES="/project/$(OUTPUT)/rootfs" \
		-v "$(CURDIR):/project" -v cmcc-speaker-minis1-buildroot:/build -v "$(DOWNLOADS):/downloads" \
		-v "$(MINIS1_PUBLIC_KEY):/cmcc-mini-s1-upgrade.pub:ro" \
		$(MINIS1_BRBUILDER) /project/tools/build-rootfs.sh mini-s1

ram-image: sources kernel-builder
	mkdir -p "$(OUTPUT)/ram"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" \
		-v "$(CURDIR):/project:ro" -v "$(CURDIR)/$(OUTPUT)/ram:/out" \
		$(MINIS1_KBUILDER) /project/$(MINIS1_BOARD)/linux/build-ram.sh

buildroot-ram-image: rootfs sources kernel-builder
	mkdir -p "$(OUTPUT)/ram-buildroot"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" \
		-v "$(CURDIR):/project:ro" -v "$(CURDIR)/$(OUTPUT)/ram-buildroot:/out" \
		$(MINIS1_KBUILDER) /project/$(MINIS1_BOARD)/linux/build-ram.sh \
		/project/$(OUTPUT)/rootfs/rootfs.cpio

nand-kernel: sources radio-sources kernel-builder
	mkdir -p "$(OUTPUT)/nand-candidate"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" \
		-v "$(CURDIR):/project:ro" -v "$(CURDIR)/$(OUTPUT)/nand-candidate:/out" \
		$(MINIS1_KBUILDER) /project/$(MINIS1_BOARD)/linux/build-ram.sh --nand-kernel

nand-images: rootfs nand-kernel
	cp "$(OUTPUT)/rootfs/rootfs.ubifs" "$(OUTPUT)/nand-candidate/system.ubifs"
	cd "$(OUTPUT)/nand-candidate" && shasum -a 256 minis1-nand.uImage system.ubifs > SHA256SUMS

.PHONY: recovery-image web-upgrade
recovery-image: rootfs sources kernel-builder
	mkdir -p "$(MINIS1_RECOVERY)"
	cd app/webui && GOOS=linux GOARCH=mipsle GOMIPS=softfloat CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" \
		-o "$(CURDIR)/$(MINIS1_RECOVERY)/cmcc-s1-upgrade" ./cmd/cmcc-s1-upgrade
	docker run --rm --platform linux/amd64 --network none \
		-v "$(CURDIR):/project:ro" -v cmcc-speaker-minis1-buildroot:/build:ro \
		-v "$(CURDIR)/$(MINIS1_RECOVERY):/out" -v "$(MINIS1_PUBLIC_KEY):/cmcc-mini-s1-upgrade.pub:ro" \
		$(MINIS1_BRBUILDER) /project/boards/cmcc-s1/recovery/make-initramfs.sh /out/recovery.cpio.gz mini-s1
	label=$$(cd app/webui && go run ./cmd/cmcc-s1-upgrade label-mini-s1 "$(MINIS1_PUBLIC_KEY)") && \
		docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" \
		-v "$(CURDIR):/project:ro" -v "$(CURDIR)/$(MINIS1_RECOVERY):/out" \
		$(MINIS1_KBUILDER) /project/$(MINIS1_BOARD)/linux/build-ram.sh --recovery /out/recovery.cpio.gz "$$label"

web-upgrade: nand-images recovery-image
	cd app/webui && go run ./cmd/cmcc-s1-upgrade pack-mini-s1 "$(abspath $(MINIS1_KEY_DIR))" "$(MINIS1_VERSION)" \
		"$$(cd "$(CURDIR)" && awk '$$2 ~ /^linux-[0-9]/ {sub(/^linux-/, "", $$2); sub(/\.tar\.xz$$/, "", $$2); print $$2}' tools/sources.lock)" \
		"$(CURDIR)/$(OUTPUT)/nand-candidate/system.ubifs" "$(CURDIR)/$(OUTPUT)/nand-candidate/minis1-nand.uImage" \
		"$(CURDIR)/$(OUTPUT)/nand-candidate/CMCC-MINI-S1-web-upgrade.tar.gz"

MINIS1_INSTALLER := $(OUTPUT)/installer
MINIS1_INSTALL_RECOVERY ?= $(MINIS1_RECOVERY)/minis1-recovery.uImage
MINIS1_INSTALL_PACKAGE ?= $(OUTPUT)/nand-candidate/CMCC-MINI-S1-web-upgrade.tar.gz
MINIS1_STOCK_UBOOT ?=
MINIS1_LLVM_BIN ?= /opt/homebrew/opt/llvm/bin

.PHONY: installer-image first-install-tool
installer-image: sources kernel-builder rootfs-builder
	test -s "$(MINIS1_INSTALL_RECOVERY)" && test -s "$(MINIS1_PUBLIC_KEY)"
	mkdir -p "$(MINIS1_INSTALLER)"
	cd app/webui && GOOS=linux GOARCH=mipsle GOMIPS=softfloat CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" \
		-o "$(CURDIR)/$(MINIS1_INSTALLER)/cmcc-s1-upgrade" ./cmd/cmcc-s1-upgrade
	docker run --rm --platform linux/amd64 --network none \
		-v "$(CURDIR):/project:ro" -v cmcc-speaker-minis1-buildroot:/build:ro \
		-v "$(CURDIR)/$(MINIS1_INSTALLER):/out" -v "$(MINIS1_PUBLIC_KEY):/cmcc-mini-s1-upgrade.pub:ro" \
		-v "$(abspath $(MINIS1_INSTALL_RECOVERY)):/recovery.uImage:ro" \
		$(MINIS1_BRBUILDER) /project/boards/cmcc-s1/recovery/make-initramfs.sh /out/installer.cpio.gz mini-s1 /recovery.uImage
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" \
		-v "$(CURDIR):/project:ro" -v "$(CURDIR)/$(MINIS1_INSTALLER):/out" \
		$(MINIS1_KBUILDER) /project/$(MINIS1_BOARD)/linux/build-ram.sh --installer /out/installer.cpio.gz first-install

first-install-tool: installer-image
	test -s "$(MINIS1_STOCK_UBOOT)"
	cd app/webui && go run ./cmd/cmcc-s1-upgrade verify-mini-s1 "$(MINIS1_PUBLIC_KEY)" "$(abspath $(MINIS1_INSTALL_PACKAGE))"
	python3 $(MINIS1_BOARD)/installer/bundle.py "$(MINIS1_INSTALLER)" "$(MINIS1_STOCK_UBOOT)" \
		"$(MINIS1_LLVM_BIN)" "$(MINIS1_INSTALL_PACKAGE)" "$(MINIS1_INSTALL_RECOVERY)" "$(MINIS1_PUBLIC_KEY)"

MINIS1_WINDOWS := $(OUTPUT)/installer-windows
MINIS1_WINDOWS_RECOVERY := $(MINIS1_WINDOWS)/recovery
MINIS1_WINDOWS_DEPS ?= $(CURDIR)/.cache/mini-s1-windows

.PHONY: windows-installer-image first-install-tool-windows
windows-installer-image: sources kernel-builder rootfs-builder
	test -s "$(MINIS1_PUBLIC_KEY)"
	mkdir -p "$(MINIS1_WINDOWS_RECOVERY)"
	cd app/webui && GOOS=linux GOARCH=mipsle GOMIPS=softfloat CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" \
		-o "$(CURDIR)/$(MINIS1_WINDOWS)/cmcc-s1-upgrade" ./cmd/cmcc-s1-upgrade
	docker run --rm --platform linux/amd64 --network none \
		-v "$(CURDIR):/project:ro" -v cmcc-speaker-minis1-buildroot:/build:ro \
		-v "$(CURDIR)/$(MINIS1_WINDOWS):/out" -v "$(MINIS1_PUBLIC_KEY):/cmcc-mini-s1-upgrade.pub:ro" \
		$(MINIS1_BRBUILDER) /project/boards/cmcc-s1/recovery/make-initramfs.sh /out/recovery/recovery.cpio.gz mini-s1 "" ncm
	label=$$(cd app/webui && go run ./cmd/cmcc-s1-upgrade label-mini-s1 "$(MINIS1_PUBLIC_KEY)") && \
		docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" \
		-v "$(CURDIR):/project:ro" -v "$(CURDIR)/$(MINIS1_WINDOWS_RECOVERY):/out" \
		$(MINIS1_KBUILDER) /project/$(MINIS1_BOARD)/linux/build-ram.sh --windows-recovery /out/recovery.cpio.gz "$$label"
	docker run --rm --platform linux/amd64 --network none \
		-v "$(CURDIR):/project:ro" -v cmcc-speaker-minis1-buildroot:/build:ro \
		-v "$(CURDIR)/$(MINIS1_WINDOWS):/out" -v "$(MINIS1_PUBLIC_KEY):/cmcc-mini-s1-upgrade.pub:ro" \
		$(MINIS1_BRBUILDER) /project/boards/cmcc-s1/recovery/make-initramfs.sh /out/installer.cpio.gz mini-s1 /out/recovery/minis1-recovery.uImage ncm
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" \
		-v "$(CURDIR):/project:ro" -v "$(CURDIR)/$(MINIS1_WINDOWS):/out" \
		$(MINIS1_KBUILDER) /project/$(MINIS1_BOARD)/linux/build-ram.sh --windows-installer /out/installer.cpio.gz first-install

first-install-tool-windows: windows-installer-image
	test -s "$(MINIS1_STOCK_UBOOT)"
	sh $(MINIS1_BOARD)/installer/fetch-windows-deps.sh "$(MINIS1_WINDOWS_DEPS)"
	cd app/webui && go run ./cmd/cmcc-s1-upgrade verify-mini-s1 "$(MINIS1_PUBLIC_KEY)" "$(abspath $(MINIS1_INSTALL_PACKAGE))"
	python3 $(MINIS1_BOARD)/installer/bundle.py "$(MINIS1_WINDOWS)" "$(MINIS1_STOCK_UBOOT)" \
		"$(MINIS1_LLVM_BIN)" "$(MINIS1_INSTALL_PACKAGE)" "$(MINIS1_WINDOWS_RECOVERY)/minis1-recovery.uImage" \
		"$(MINIS1_PUBLIC_KEY)" --windows-deps "$(MINIS1_WINDOWS_DEPS)"

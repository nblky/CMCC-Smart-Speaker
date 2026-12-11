MINIS1_BOARD := boards/mini-s1
MINIS1_KBUILDER := cmcc-speaker-minis1-kernel:local
MINIS1_BRBUILDER := cmcc-speaker-minis1-buildroot:local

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

rootfs: rootfs-builder radio-sources
	./tools/fetch-sources.sh buildroot
	mkdir -p "$(OUTPUT)/rootfs" "$(DOWNLOADS)"
	docker run --rm --platform linux/amd64 -e FORCE_UNSAFE_CONFIGURE=1 -e JOBS="$(JOBS)" \
		-v "$(CURDIR):/project" -v cmcc-speaker-minis1-buildroot:/build -v "$(DOWNLOADS):/downloads" \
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

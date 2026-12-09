SL1_BOARD := boards/cmcc-sl1
SL1_UBI_IMAGE := cmcc-speaker-sl1-ubi:local
UBI_EXTRACT ?= ubireader_extract_files

.PHONY: firmware images sources rootfs-builder sl1-web sl1-ubi-builder sl1-check-inputs
firmware: images

sources:
	./tools/fetch-sources.sh buildroot arm-gnu-toolchain

rootfs-builder:
	docker build --platform linux/arm64 -t $(BUILDER) -f tools/docker/buildroot.Dockerfile tools/docker

sl1-web: sources rootfs-builder
	mkdir -p "$(OUTPUT)/buildroot" "$(DOWNLOADS)"
	docker run --rm --platform linux/arm64 -e JOBS="$(JOBS)" \
		-v "$(CURDIR):/project" -v cmcc-speaker-sl1-arm64:/build -v "$(DOWNLOADS):/downloads" \
		$(BUILDER) /project/$(SL1_BOARD)/build-web.sh

sl1-ubi-builder:
	docker build --platform linux/arm64 -t $(SL1_UBI_IMAGE) -f $(SL1_BOARD)/userdata/Containerfile $(SL1_BOARD)/userdata

sl1-check-inputs:
	@$(SL1_BOARD)/package.sh --check-inputs "$(SL1_BOOT_FIT)" "$(SL1_ROOTFS_UBI)"

images: sl1-check-inputs sl1-web sl1-ubi-builder
	UBI_EXTRACT="$(UBI_EXTRACT)" SL1_UBI_IMAGE="$(SL1_UBI_IMAGE)" \
		$(SL1_BOARD)/package.sh "$(SL1_BOOT_FIT)" "$(SL1_ROOTFS_UBI)" "$(OUTPUT)"

MINIS1_BOARD := boards/mini-s1
MINIS1_KBUILDER := cmcc-speaker-minis1-kernel:local

.DEFAULT_GOAL := ram-image

.PHONY: sources kernel-builder ram-image
sources:
	./tools/fetch-sources.sh linux
	SOURCES_LOCK="$(MINIS1_BOARD)/busybox.lock" ./tools/fetch-sources.sh busybox

kernel-builder:
	docker build --platform linux/arm64 -t $(MINIS1_KBUILDER) -f tools/docker/mips-kernel.Dockerfile tools/docker

ram-image: sources kernel-builder
	mkdir -p "$(OUTPUT)/ram"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" \
		-v "$(CURDIR):/project:ro" -v "$(CURDIR)/$(OUTPUT)/ram:/out" \
		$(MINIS1_KBUILDER) /project/$(MINIS1_BOARD)/linux/build-ram.sh

# Opt-in S1 system. Keep the legacy kernel, rootfs and recovery build independent.
SOS_DIR := boards/cmcc-s1/speaker-os
S1_RADIO ?= dual
ifeq ($(S1_RADIO),dual)
SOS_RADIO := $(SOS_DIR)/radio
SOS_RADIO_SUFFIX := -radio
SOS_RADIO_DEPS := $(wildcard $(SOS_RADIO)/*)
SOS_RADIO_BUILD := -e CMCC_DUAL_RADIO=1
SOS_RADIO_STAGE = -v "$(CURDIR)/$(SOS_OUT)/kernel:/staged/radio:ro"
SOS_RADIO_KERNEL := cmcc-speaker-kernel-radio:local
else ifneq ($(S1_RADIO),stock)
$(error S1_RADIO must be stock or dual)
endif
SOS_OUT := $(OUTPUT)/speaker-os$(SOS_RADIO_SUFFIX)
SOS_LOCK := $(SOS_DIR)/sources.lock
SOS_VOLUME ?= cmcc-speaker-os-s1$(SOS_RADIO_SUFFIX)
SOS_VERSION = $(FIRMWARE_VERSION)-s1rust.32$(if $(SOS_RADIO),-radio2)
SOS_UPGRADE := $(SOS_OUT)/upgrade
SOS_PACKAGE := CMCC-S1-speaker-os-web-upgrade.tar.gz
SOS_PYTHON ?= python3
SOS_INPUTS = $(foreach input,$(filter-out app,$(PROJECT_INPUTS)) app/webui,-v "$(CURDIR)/$(input):/project/$(input):ro")

.PHONY: speaker-os-kernel speaker-os-kernel-sources
speaker-os-kernel-sources:
	./tools/fetch-sources.sh wireless-regdb rtl8723ds-fw
	SOURCES_LOCK=$(SOS_DIR)/kernel.lock ./tools/fetch-sources.sh linux

ifneq ($(SOS_RADIO),)
	SOURCES_LOCK=$(SOS_RADIO)/sources.lock ./tools/fetch-sources.sh aic8800
endif

.PHONY: speaker-os-board-builder
speaker-os-board-builder: kernel-builder
ifneq ($(SOS_RADIO),)
	docker build --platform linux/arm64 -t $(SOS_RADIO_KERNEL) -f $(SOS_RADIO)/kernel.Dockerfile tools/docker
endif
SOS_KERNEL_STAMP := $(SOS_OUT)/kernel/$(if $(SOS_RADIO),radio.sha256,Image.gz)
speaker-os-kernel: $(SOS_KERNEL_STAMP)
$(SOS_KERNEL_STAMP): $(RTL_KERNEL_INPUTS) $(wildcard boards/cmcc-s1/linux/*) $(SOS_RADIO_DEPS) $(SOS_DIR)/kernel.sh $(SOS_DIR)/kernel.lock tools/docker/kernel.Dockerfile | speaker-os-kernel-sources speaker-os-board-builder
	mkdir -p "$(@D)"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" $(SOS_RADIO_BUILD) \
		$(SOS_INPUTS) -v "$(CURDIR)/$(@D):/out" \
		$(or $(SOS_RADIO_KERNEL),$(KBUILDER)) /project/boards/cmcc-s1/linux/build.sh speaker-os

.PHONY: speaker-os-kws speaker-os-kws-sources speaker-os-kws-graphs
speaker-os-kws-sources:
	SOURCES_LOCK=$(SOS_LOCK) ./tools/fetch-sources.sh sherpa

speaker-os-kws-graphs: speaker-os-kws-sources rootfs-builder
	./tools/fetch-sources.sh arm-gnu-toolchain
	docker run --rm --platform linux/arm64 --network none $(SOS_INPUTS) \
		-v $(SOS_VOLUME):/build $(BUILDER) sh /project/tools/prepare-arm64-toolchain.sh
	mkdir -p $(SOS_OUT)/kws
	docker run --rm --platform linux/arm64 --network none \
		-v $(SOS_VOLUME):/build:ro -v "$(CURDIR)/.cache/sources:/project/.cache/sources:ro" \
		-v "$(CURDIR)/services/cmcc-kws:/project/services/cmcc-kws:ro" -v "$(CURDIR)/$(SOS_OUT)/kws:/out" \
		$(BUILDER) sh /project/services/cmcc-kws/install.sh /out
	# The runtime adds per-stream keywords to this empty, regular file.
	: > "$(SOS_OUT)/kws/usr/share/cmcc-kws/base.txt"

# The full SDK runtime converts ONNX on the builder. Only the runtime for the
# three converted ORT graphs is installed on S1. Retain a checked build cache
# across changes to the Web UI, the keyword and the KWS front end.
ORT_JOBS ?= 4
SOS_ORT := $(SOS_OUT)/runtime
SOS_ORT_INPUTS := services/cmcc-kws/runtime.lock services/cmcc-kws/build-runtime.sh \
        services/cmcc-kws/model-inputs.sha256 services/cmcc-kws/convert.c services/cmcc-kws/install.sh \
        services/cmcc-kws/build-library.sh $(SOS_LOCK) tools/docker/buildroot.Dockerfile
SOS_ORT_FILES := libonnxruntime.so operators.config LICENSE ThirdPartyNotices.txt
# Recompute the input fingerprint even after restoring a cache with newer mtimes.
# Different conversions of the same ONNX models can reorder ORT graph bytes.
$(SOS_ORT)/inputs.sha256: speaker-os-kws-graphs $(SOS_ORT_INPUTS)
	mkdir -p "$(@D)"
	shasum -a 256 $(SOS_ORT_INPUTS) > "$@.new"
	if cmp -s "$@.new" "$@"; then rm "$@.new"; else mv "$@.new" "$@"; rm -f "$(@D)/SHA256SUMS"; fi

$(SOS_ORT)/SHA256SUMS: $(SOS_ORT)/inputs.sha256
	SOURCES_LOCK=services/cmcc-kws/runtime.lock ./tools/fetch-sources.sh ort
	mkdir -p "$(@D)"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(ORT_JOBS)" \
		-v "$(CURDIR)/.cache/sources:/project/.cache/sources:ro" \
		-v "$(CURDIR)/services/cmcc-kws:/project/services/cmcc-kws:ro" \
		-v "$(CURDIR)/$(SOS_OUT)/kws/usr/share/cmcc-kws:/models:ro" -v "$(CURDIR)/$(@D):/out" \
		$(BUILDER) sh /project/services/cmcc-kws/build-runtime.sh
	cd "$(@D)" && shasum -a 256 $(SOS_ORT_FILES) > SHA256SUMS.new && mv SHA256SUMS.new SHA256SUMS

speaker-os-kws: $(SOS_ORT)/SHA256SUMS
	shasum -a 256 $(SOS_ORT_INPUTS) | cmp - "$(SOS_ORT)/inputs.sha256"
	cd "$(SOS_ORT)" && shasum -a 256 $(SOS_ORT_FILES) | cmp - SHA256SUMS
	cmp "$(SOS_ORT)/LICENSE" "$(SOS_OUT)/kws/usr/share/licenses/cmcc-kws/sherpa-ort-1.28.2-LICENSE"
	cmp "$(SOS_ORT)/ThirdPartyNotices.txt" "$(SOS_OUT)/kws/usr/share/licenses/cmcc-kws/sherpa-ort-1.28.2-ThirdPartyNotices.txt"
	install -m 755 "$(SOS_ORT)/libonnxruntime.so" "$(SOS_OUT)/kws/usr/lib/libonnxruntime.so"

.PHONY: test-speaker-os-kws
test-speaker-os-kws:
	test -s "$(KWS_SAMPLES)/positive.pcm" && test -s "$(KWS_SAMPLES)/negative.pcm"
	docker run --rm --platform linux/arm64 --network none --memory=256m \
		-e KWS_STREAM_MINUTES="$(KWS_STREAM_MINUTES)" \
		$(if $(KWS_CORPUS),-v "$(abspath $(KWS_CORPUS))/clips:/corpus/clips:ro" -v "$(abspath $(KWS_CORPUS))/holdout:/corpus/holdout:ro") \
		-v $(SOS_VOLUME):/build:ro -v "$(CURDIR)/$(SOS_OUT)/kws:/kws:ro" \
		$(if $(KWS_COMPARE_LIBRARY),-v "$(abspath $(KWS_COMPARE_LIBRARY)):/kws/usr/lib/libsherpa-onnx-c-api.so:ro") \
		-v "$(CURDIR)/$(SOS_OUT)/kws/usr/share/cmcc-kws:/usr/share/cmcc-kws:ro" \
		-v "$(abspath $(KWS_SAMPLES))/positive.pcm:/samples/positive.pcm:ro" \
		-v "$(abspath $(KWS_SAMPLES))/negative.pcm:/samples/negative.pcm:ro" \
		$(if $(KWS_ALTERNATE),-v "$(abspath $(KWS_ALTERNATE)):/samples/alternate.pcm:ro") \
		-v "$(CURDIR)/services/cmcc-kws/test.py:/test.py:ro" $(BUILDER) python3 /test.py

# Keep this longer regression independent from ordinary single-sample playback.
# The optional previous tree is mounted read-only for a matched benchmark.
KWS_BENCH_TREE ?= $(SOS_OUT)/kws
.PHONY: test-speaker-os-kws-background
test-speaker-os-kws-background:
	test -s "$(KWS_SAMPLES)/positive.pcm" && test -s "$(KWS_SAMPLES)/negative.pcm"
	test -d "$(KWS_CORPUS)/independent" && test -d "$(KWS_CORPUS)/commands/3" && test -x "$(KWS_BENCH_TREE)/usr/bin/cmcc-kws"
	docker run --rm --platform linux/arm64 --network none --memory=256m -e KWS_BACKGROUND=1 \
		-v $(SOS_VOLUME):/build:ro -v "$(abspath $(KWS_BENCH_TREE)):/kws:ro" \
		$(if $(KWS_COMPARE_RUNTIME),-v "$(abspath $(KWS_COMPARE_RUNTIME)):/kws/usr/lib/libonnxruntime.so:ro") \
		-v "$(abspath $(KWS_BENCH_TREE))/usr/share/cmcc-kws:/usr/share/cmcc-kws:ro" \
		-v "$(abspath $(KWS_CORPUS)):/corpus:ro" -v "$(abspath $(KWS_SAMPLES)):/samples:ro" \
		-v "$(CURDIR)/services/cmcc-kws:/src:ro" $(BUILDER) python3 -B /src/test.py

.PHONY: speaker-os-ui speaker-os-rootfs speaker-os-images speaker-os
speaker-os-ui: app/speaker-ui/node_modules/.cmcc-lock
	cd app/speaker-ui && npm run build

app/speaker-ui/node_modules/.cmcc-lock: app/speaker-ui/package-lock.json app/speaker-ui/package.json
	cd app/speaker-ui && npm ci --no-audit --no-fund && touch node_modules/.cmcc-lock

define SOS_CHECK_TARGET
	docker run --rm --platform linux/arm64 --network none -v $(SOS_VOLUME):/build:ro $(SOS_RADIO_STAGE) \
		-v "$(CURDIR)/.cache/sources:/project/.cache/sources:ro" -v "$(CURDIR)/$(SOS_DIR)/test:/test:ro" \
		$(BUILDER) python3 /test/validate.py
endef

.PHONY: test-speaker-os-radio
test-speaker-os-radio:
	python3 $(SOS_DIR)/test/test_radio.py -v

.PHONY: verify-speaker-os-target
verify-speaker-os-target:
	$(SOS_CHECK_TARGET)

speaker-os-rootfs: sserverd speaker-os-kws $(if $(SOS_RADIO),speaker-os-kernel)
	$(if $(SERVICE_PUBLIC_KEY),test -f "$(SERVICE_PUBLIC_KEY)" && test "$$(wc -c < "$(SERVICE_PUBLIC_KEY)")" -eq 32)
	./tools/fetch-sources.sh buildroot
	SOURCES_LOCK=$(SOS_LOCK) ./tools/fetch-sources.sh esphome
	mkdir -p "$(SOS_OUT)/rootfs" "$(DOWNLOADS)"
	docker run --rm --platform linux/arm64 -e FORCE_UNSAFE_CONFIGURE=1 -e JOBS="$(JOBS)" \
		-e PROFILE -e FIRMWARE_VERSION="$(SOS_VERSION)" -e CMCC_SPEAKER_OS=1 -e CMCC_ROOTFS_IMAGES=/images \
		$(SOS_INPUTS) $(SOS_RADIO_STAGE) -v $(SOS_VOLUME):/build -v "$(DOWNLOADS):/downloads" \
		$(if $(SERVICE_PUBLIC_KEY),-v "$(abspath $(SERVICE_PUBLIC_KEY)):/staged/service.pub:ro") \
		-v "$(CURDIR)/$(SSERVERD_OUT)/cmcc-sserverd:/staged/cmcc-sserverd:ro" \
		-v "$(CURDIR)/$(SOS_OUT)/kws:/staged/kws:ro" \
		-v "$(CURDIR)/$(SOS_OUT)/rootfs:/images" $(BUILDER) /project/tools/build-rootfs.sh cmcc-s1
	$(SOS_CHECK_TARGET)

speaker-os-images: speaker-os-kernel speaker-os-rootfs $(if $(SOS_RADIO),test-speaker-os-radio)
	python3 boards/cmcc-s1/make-images.py "$(SOS_OUT)"
	python3 $(SOS_DIR)/test/images.py "$(SOS_OUT)" $(if $(SOS_RADIO),--dual-radio)
	cd "$(SOS_OUT)/images" && shasum -a 256 boot.img boot-ram.img linux.dtb system.ubi > SHA256SUMS

speaker-os: speaker-os-images

.PHONY: speaker-os-virt-kernel
speaker-os-virt-kernel: $(SOS_OUT)/virt/Image
$(SOS_OUT)/virt/Image: $(RTL_KERNEL_INPUTS) $(wildcard boards/cmcc-s1/linux/*) $(SOS_DIR)/kernel.sh $(SOS_DIR)/kernel.lock tools/docker/kernel.Dockerfile | speaker-os-kernel-sources kernel-builder
	mkdir -p "$(@D)"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" \
		$(SOS_INPUTS) -v "$(CURDIR)/$(@D):/out" \
		$(KBUILDER) /project/boards/cmcc-s1/linux/build.sh speaker-os-virt

.PHONY: test-speaker-os-qemu speaker-os-test-tools
speaker-os-test-tools:
	mkdir -p "$(SOS_OUT)/virt"
	test -s "$(SOS_OUT)/images/system.ubi" && test -s "$(SOS_OUT)/rootfs/rootfs.cpio.xz"
	docker run --rm --platform linux/arm64 --network none -v $(SOS_VOLUME):/build:ro \
		-v "$(CURDIR)/$(SOS_DIR)/test:/test:ro" -v "$(CURDIR)/$(SOS_OUT)/virt:/out" \
		$(BUILDER) sh -ec 'cd /build/cmcc-s1/target; mkdir -p /out/bin /out/lib; \
		cp bin/busybox /out/bin/; cp usr/sbin/ubiattach usr/sbin/ubimkvol /out/; \
		cp -L lib/ld-linux-aarch64.so.1 lib/libc.so.6 lib/libresolv.so.2 /out/lib/; \
		/build/toolchain/bin/aarch64-none-linux-gnu-gcc -shared -Os -fPIC -s /test/pace.c -o /out/pace.so; \
		for tool in put keys mixer peer; do /build/toolchain/bin/aarch64-none-linux-gnu-gcc -Os -Wall -Werror -s /test/$$tool.c -o /out/$$tool; done'

test-speaker-os-qemu: speaker-os-virt-kernel speaker-os-test-tools
	python3 $(SOS_DIR)/test/verify.py "$(SOS_OUT)"

.PHONY: test-speaker-os-peers
test-speaker-os-peers: speaker-os-test-tools
	test -s "$(SOS_OUT)/virt/Image" && test -s "$(SOS_OUT)/trial/rootfs.cpio.xz"
	"$(or $(PEER_PYTHON),$(SOS_PYTHON))" $(SOS_DIR)/test/peer.py "$(SOS_OUT)" esphome
	"$(or $(PEER_PYTHON),$(SOS_PYTHON))" $(SOS_DIR)/test/peer.py "$(SOS_OUT)" sendspin

.PHONY: test-speaker-os-web-bench
test-speaker-os-web-bench: speaker-os-virt-kernel speaker-os-test-tools
	python3 $(SOS_DIR)/test/web_bench.py "$(SOS_OUT)"

.PHONY: test-speaker-os-mixer-bench
test-speaker-os-mixer-bench: speaker-os-virt-kernel speaker-os-test-tools
	python3 $(SOS_DIR)/test/mixer_bench.py "$(SOS_OUT)"

.PHONY: speaker-os-upgrade verify-speaker-os-upgrade test-speaker-os-voice
# Keep Recovery's board-specific DTB and the corresponding normal boot image paired.
speaker-os-upgrade: speaker-os-images
	mkdir -p "$(SOS_UPGRADE)"
	cd app/webui && go build -o "$(abspath $(SOS_UPGRADE))/cmcc-upgrade" ./cmd/cmcc-upgrade
	cd app/webui && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" \
		-o "$(abspath $(SOS_UPGRADE))/cmcc-upgrade-arm64" ./cmd/cmcc-upgrade
	docker run --rm --platform linux/arm64 --network none $(SOS_INPUTS) \
		-v $(SOS_VOLUME):/build:ro -v "$(abspath $(SOS_UPGRADE)):/out" \
		$(BUILDER) /project/boards/common/make-initramfs.sh /out/recovery.cpio.gz
	python3 boards/cmcc-s1/recovery/make-images.py "$(SOS_OUT)/kernel" "$(SOS_UPGRADE)" "$$($(SOS_UPGRADE)/cmcc-upgrade label)"
	python3 boards/cmcc-s1/recovery/check-recovery.py "$(SOS_UPGRADE)/recovery.img" "$$($(SOS_UPGRADE)/cmcc-upgrade label)"
	"$(SOS_UPGRADE)/cmcc-upgrade" pack "$(SOS_VERSION)" "$$(cat $(SOS_OUT)/kernel/kernel.release)" \
		"$(SOS_OUT)/rootfs/rootfs.ubifs" "$(SOS_UPGRADE)/boot.img" "$(SOS_UPGRADE)/$(SOS_PACKAGE)"
	cd "$(SOS_UPGRADE)" && ./cmcc-upgrade verify "$(SOS_PACKAGE)" && shasum -a 256 "$(SOS_PACKAGE)" > SHA256SUMS

verify-speaker-os-upgrade:
	cd "$(SOS_UPGRADE)" && shasum -a 256 -c SHA256SUMS
	cd app/webui && go run ./cmd/cmcc-upgrade verify "$(abspath $(SOS_UPGRADE))/$(SOS_PACKAGE)"

test-speaker-os-voice: test-speaker-os-kws
	mkdir -p "$(SOS_OUT)/test"
	docker run --rm --platform linux/arm64 --network none -v $(SOS_VOLUME):/build:ro \
		-v "$(abspath $(SOS_OUT))/test:/export" -v "$(abspath $(SOS_OUT))/kws:/kws:ro" $(BUILDER) \
		sh -ec 'cd /build/cmcc-s1/target; for file in usr/bin/cmcc-kws usr/lib/libonnxruntime.so usr/lib/libsherpa-onnx-c-api.so usr/share/cmcc-kws/*; do \
		cmp "$$file" "/kws/$$file"; done; cp usr/bin/linux-voice-assistant-cpp /export/voice'
	SOS_VOLUME="$(SOS_VOLUME)" "$(SOS_PYTHON)" tools/test-esphome-runtime.py cmcc-s1 "$(SOS_OUT)/test/voice" \
		--kws "$(SOS_OUT)/kws" --sample "$(KWS_SAMPLES)/positive.pcm"

.PHONY: test-speaker-os-recovery
test-speaker-os-recovery: speaker-os-virt-kernel verify-speaker-os-upgrade
	python3 $(SOS_DIR)/test/verify.py "$(SOS_OUT)" --mode recovery

.PHONY: test-speaker-os-install test-speaker-os-cross test-speaker-os-usb
test-speaker-os-install: speaker-os-virt-kernel speaker-os-test-tools verify-speaker-os-upgrade
	python3 $(SOS_DIR)/test/verify.py "$(SOS_OUT)" --mode install

test-speaker-os-cross: speaker-os-virt-kernel speaker-os-test-tools verify-speaker-os-upgrade
	test -s "$(PREVIOUS_RECOVERY)/recovery.img" && test -s "$(PREVIOUS_PACKAGE)"
	cd app/webui && go run ./cmd/cmcc-upgrade verify "$(abspath $(PREVIOUS_PACKAGE))"
	python3 $(SOS_DIR)/test/verify.py "$(SOS_OUT)" --mode cross \
		--previous-recovery "$(PREVIOUS_RECOVERY)" --previous-package "$(PREVIOUS_PACKAGE)"

test-speaker-os-usb:
	python3 $(SOS_DIR)/test/test_usb.py -v
	python3 $(SOS_DIR)/test/test_isolated.py -v
	python3 $(SOS_DIR)/test/test_ram_boot.py -v
	python3 $(SOS_DIR)/test/test_measure.py -v
	python3 $(SOS_DIR)/test/test_capture_watch.py -v
	python3 $(SOS_DIR)/test/test_hardware.py -v
	python3 $(SOS_DIR)/test/test_stage_space.py -v

# Use only synthetic speech. Only the explicit USB target streams the bundle
# to an already authorized shell, where it is unpacked and run on tmpfs.
.PHONY: test-speaker-os-isolated speaker-os-usb-isolated
test-speaker-os-isolated speaker-os-usb-isolated: verify-speaker-os-evidence
	test -f "$(KWS_SAMPLES)/positive.pcm" && test -f "$(KWS_SAMPLES)/negative.pcm"
	python3 $(SOS_DIR)/test/isolated.py "$(SOS_OUT)" "$(KWS_SAMPLES)" "$(BUILDER)" "$(SOS_VOLUME)" \
		$(if $(filter speaker-os-usb-isolated,$@),--usb)

# Opt-in, read-only. No normal build or emulated test accesses a speaker.
.PHONY: speaker-os-usb-check speaker-os-usb-installed speaker-os-usb-trial
speaker-os-usb-check speaker-os-usb-installed speaker-os-usb-trial: verify-speaker-os-upgrade
	python3 $(SOS_DIR)/test/usb.py "$(SOS_UPGRADE)/$(SOS_PACKAGE)" $(if $(filter speaker-os-usb-installed,$@),--running,$(if $(filter speaker-os-usb-trial,$@),--trial))

.PHONY: speaker-os-usb-check-mic-open speaker-os-usb-check-mic-closed
speaker-os-usb-check-mic-open speaker-os-usb-check-mic-closed: verify-speaker-os-upgrade
	python3 $(SOS_DIR)/test/usb.py "$(SOS_UPGRADE)/$(SOS_PACKAGE)" --trial-mic $(patsubst speaker-os-usb-check-mic-%,%,$@)

.PHONY: speaker-os-usb-watch-mic
speaker-os-usb-watch-mic: verify-speaker-os-upgrade
	python3 $(SOS_DIR)/test/capture_watch.py "$(SOS_UPGRADE)/$(SOS_PACKAGE)" --seconds "$(or $(WATCH_SECONDS),60)"

.PHONY: speaker-os-usb-board speaker-os-usb-baseline-mic
speaker-os-usb-board:
	python3 $(SOS_DIR)/test/usb_board.py

speaker-os-usb-baseline-mic:
	python3 $(SOS_DIR)/test/capture_baseline.py --seconds "$(or $(WATCH_SECONDS),60)"

# Separate from the normal NAND-capable kernel and both upgrade packaging paths.
.PHONY: speaker-os-trial-kernel speaker-os-trial
SOS_TRIAL_STAMP := $(SOS_OUT)/trial/kernel/$(if $(SOS_RADIO),radio.sha256,Image.gz)
speaker-os-trial-kernel: $(SOS_TRIAL_STAMP)
$(SOS_TRIAL_STAMP): $(RTL_KERNEL_INPUTS) $(wildcard boards/cmcc-s1/linux/*) $(SOS_RADIO_DEPS) boards/cmcc-s1/dvfs/ram-radio.c $(SOS_DIR)/kernel.sh $(SOS_DIR)/kernel.lock tools/docker/kernel.Dockerfile | speaker-os-kernel-sources speaker-os-board-builder
	mkdir -p "$(@D)"
	docker run --rm --platform linux/arm64 --network none -e JOBS="$(JOBS)" $(SOS_RADIO_BUILD) \
		$(SOS_INPUTS) -v "$(CURDIR)/$(@D):/out" \
		$(or $(SOS_RADIO_KERNEL),$(KBUILDER)) /project/boards/cmcc-s1/linux/build.sh speaker-os-trial

speaker-os-trial: speaker-os-trial-kernel
	test -s "$(SOS_OUT)/rootfs/rootfs.cpio.xz"
	python3 $(SOS_DIR)/test/trial.py "$(SOS_OUT)"
	cd "$(SOS_OUT)/trial/images" && shasum -a 256 boot-ram.img > SHA256SUMS

.PHONY: test-speaker-os-trial
test-speaker-os-trial: speaker-os-trial speaker-os-virt-kernel speaker-os-test-tools
	python3 $(SOS_DIR)/test/verify.py "$(SOS_OUT)" --mode trial

# Reuse the exact artifacts under review. Never rebuild, upload or open a device.
.PHONY: speaker-os-acceptance
speaker-os-acceptance:
	test -s "$(PREVIOUS_RECOVERY)/recovery.img" && test -s "$(PREVIOUS_PACKAGE)"
	python3 $(SOS_DIR)/test/acceptance.py "$(SOS_OUT)" "$(PREVIOUS_RECOVERY)" "$(PREVIOUS_PACKAGE)" \
		--spec-python "$(or $(SPEC_PYTHON),$(SOS_PYTHON))" $(if $(PREFLIGHT),--preflight "$(PREFLIGHT)") \
		$(if $(BASELINE),--baseline "$(BASELINE)") $(if $(MIXER_BENCH),--mixer-bench "$(MIXER_BENCH)") \
		$(if $(WEB_BENCH),--web-bench "$(WEB_BENCH)")

# No rebuild, test guest, USB access or network requests.
.PHONY: verify-speaker-os-evidence
verify-speaker-os-evidence:
	python3 $(SOS_DIR)/test/check_release.py "$(SOS_OUT)"

.PHONY: archive-speaker-os
archive-speaker-os:
	python3 $(SOS_DIR)/test/archive_release.py "$(SOS_OUT)"

# The disposable key and the standalone prototype CLI stay in a test overlay.
# The same guest also exercises the selector compiled into the actual gateway.
.PHONY: test-speaker-os-services
test-speaker-os-services: speaker-os-test-tools speaker-os-ui
	cd app/webui && go test -count=1 ./cmd/cmcc-service ./internal/service
	python3 $(SOS_DIR)/test/service_trial.py "$(SOS_OUT)" "$(BUILDER)" "$(SOS_VOLUME)" $(if $(filter 1,$(SERVICE_COLD)),--cold)

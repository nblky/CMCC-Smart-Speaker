################################################################################
#
# cmcc-sherpa-wake
#
################################################################################

CMCC_SHERPA_WAKE_VERSION = 1
CMCC_SHERPA_WAKE_SITE = $(BR2_EXTERNAL_CMCC_SPEAKER_PATH)/app/sherpa-wake
CMCC_SHERPA_WAKE_SITE_METHOD = local
CMCC_SHERPA_WAKE_LICENSE = GPL-2.0-only (daemon/bridge), Apache-2.0 (sherpa-onnx), MIT (onnxruntime, pinyin-data)
CMCC_SHERPA_WAKE_REDISTRIBUTE = YES

CMCC_SHERPA_WAKE_SOURCES = $(BR2_EXTERNAL_CMCC_SPEAKER_PATH)/.cache/sources
CMCC_SHERPA_WAKE_LIB_TAR = $(CMCC_SHERPA_WAKE_SOURCES)/sherpa-onnx-v2.0.4-linux-aarch64-shared-cpu-lib.tar.bz2
CMCC_SHERPA_WAKE_MODEL_TAR = $(CMCC_SHERPA_WAKE_SOURCES)/sherpa-onnx-kws-zipformer-zh-en-3M-2025-12-20.tar.bz2
CMCC_SHERPA_WAKE_PINYIN_TXT = $(CMCC_SHERPA_WAKE_SOURCES)/pinyin-data-5294a278.txt
CMCC_SHERPA_WAKE_LOCK = $(BR2_EXTERNAL_CMCC_SPEAKER_PATH)/tools/sources.lock

CMCC_SHERPA_WAKE_INSTALL_DIR = /opt/cmcc-sherpa-wake

define CMCC_SHERPA_WAKE_UNPACK_PREBUILT
	for f in "$(CMCC_SHERPA_WAKE_LIB_TAR)" "$(CMCC_SHERPA_WAKE_MODEL_TAR)" "$(CMCC_SHERPA_WAKE_PINYIN_TXT)"; do \
		test -s "$$f" || { echo "Missing $$f; run ./tools/fetch-sources.sh sherpa-onnx pinyin-data" >&2; exit 1; }; \
	done
	cd "$(BR2_EXTERNAL_CMCC_SPEAKER_PATH)" && awk '$$2 ~ /^(sherpa-onnx-|pinyin-data-)/ {print $$1 "  .cache/sources/" $$2}' "$(CMCC_SHERPA_WAKE_LOCK)" | sha256sum --check -
	rm -rf $(@D)/prebuilt-lib $(@D)/prebuilt-model
	mkdir -p $(@D)/prebuilt-lib $(@D)/prebuilt-model
	tar -xjf "$(CMCC_SHERPA_WAKE_LIB_TAR)" --strip-components=1 -C $(@D)/prebuilt-lib
	tar -xjf "$(CMCC_SHERPA_WAKE_MODEL_TAR)" --strip-components=1 -C $(@D)/prebuilt-model
endef
CMCC_SHERPA_WAKE_POST_RSYNC_HOOKS += CMCC_SHERPA_WAKE_UNPACK_PREBUILT

define CMCC_SHERPA_WAKE_BUILD_CMDS
	$(TARGET_CC) -std=c11 -O2 -Wall -Wextra -Werror \
		-I$(@D) -L$(@D)/prebuilt-lib/lib \
		-Wl,-rpath,$(CMCC_SHERPA_WAKE_INSTALL_DIR)/lib \
		$(@D)/daemon.c -lsherpa-onnx-c-api -lonnxruntime -lm -lpthread \
		-o $(@D)/daemon
	$(TARGET_CC) -std=c11 -O2 -Wall -Wextra -Werror \
		$(@D)/bridge.c -o $(@D)/bridge
	python3 $(@D)/make-pinyin.py "$(CMCC_SHERPA_WAKE_PINYIN_TXT)" "$(@D)/pinyin.tsv"
endef

define CMCC_SHERPA_WAKE_INSTALL_TARGET_CMDS
	$(INSTALL) -D -m 0755 $(@D)/daemon $(TARGET_DIR)$(CMCC_SHERPA_WAKE_INSTALL_DIR)/daemon
	$(INSTALL) -D -m 0755 $(@D)/bridge $(TARGET_DIR)$(CMCC_SHERPA_WAKE_INSTALL_DIR)/bridge
	$(INSTALL) -d $(TARGET_DIR)$(CMCC_SHERPA_WAKE_INSTALL_DIR)/lib $(TARGET_DIR)$(CMCC_SHERPA_WAKE_INSTALL_DIR)/models
	$(INSTALL) -m 0755 $(@D)/prebuilt-lib/lib/libsherpa-onnx-c-api.so $(TARGET_DIR)$(CMCC_SHERPA_WAKE_INSTALL_DIR)/lib/
	$(INSTALL) -m 0755 $(@D)/prebuilt-lib/lib/libonnxruntime.so $(TARGET_DIR)$(CMCC_SHERPA_WAKE_INSTALL_DIR)/lib/
	$(INSTALL) -m 0644 $(@D)/prebuilt-model/encoder-epoch-13-avg-2-chunk-16-left-64.int8.onnx $(TARGET_DIR)$(CMCC_SHERPA_WAKE_INSTALL_DIR)/models/encoder.onnx
	$(INSTALL) -m 0644 $(@D)/prebuilt-model/decoder-epoch-13-avg-2-chunk-16-left-64.onnx $(TARGET_DIR)$(CMCC_SHERPA_WAKE_INSTALL_DIR)/models/decoder.onnx
	$(INSTALL) -m 0644 $(@D)/prebuilt-model/joiner-epoch-13-avg-2-chunk-16-left-64.int8.onnx $(TARGET_DIR)$(CMCC_SHERPA_WAKE_INSTALL_DIR)/models/joiner.onnx
	$(INSTALL) -m 0644 $(@D)/prebuilt-model/tokens.txt $(TARGET_DIR)$(CMCC_SHERPA_WAKE_INSTALL_DIR)/models/tokens.txt
	$(INSTALL) -m 0644 $(@D)/prebuilt-model/en.phone $(TARGET_DIR)$(CMCC_SHERPA_WAKE_INSTALL_DIR)/models/en.phone
	$(INSTALL) -m 0644 $(@D)/pinyin.tsv $(TARGET_DIR)$(CMCC_SHERPA_WAKE_INSTALL_DIR)/models/pinyin.tsv
	printf 'n ǐ h ǎo x iǎo zh ì @你好小智\nh é m iáo h é m iáo @和苗和苗\n' > $(TARGET_DIR)$(CMCC_SHERPA_WAKE_INSTALL_DIR)/default-keywords.txt
	chmod 0644 $(TARGET_DIR)$(CMCC_SHERPA_WAKE_INSTALL_DIR)/default-keywords.txt
	$(INSTALL) -d $(TARGET_DIR)/opt/cmcc-factory-wake
	ln -snf $(CMCC_SHERPA_WAKE_INSTALL_DIR)/bridge $(TARGET_DIR)/opt/cmcc-factory-wake/run
	ln -snf $(CMCC_SHERPA_WAKE_INSTALL_DIR)/bridge $(TARGET_DIR)/opt/cmcc-factory-wake/listen
endef

$(eval $(generic-package))

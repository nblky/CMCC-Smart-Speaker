################################################################################
#
# linux-voice-assistant-cpp
#
################################################################################

LINUX_VOICE_ASSISTANT_CPP_VERSION = a18e3cb6e715e3aefa7a834594c53c1ef8da9e55
LINUX_VOICE_ASSISTANT_CPP_SITE = $(call github,nblky,voice-music-assistant,$(LINUX_VOICE_ASSISTANT_CPP_VERSION))
LINUX_VOICE_ASSISTANT_CPP_SOURCE = voice-music-assistant-$(LINUX_VOICE_ASSISTANT_CPP_VERSION).tar.gz
LINUX_VOICE_ASSISTANT_CPP_SUBDIR = buildroot/package/thirdreality/linux-voice-assistant-cpp
LINUX_VOICE_ASSISTANT_CPP_LICENSE = Apache-2.0, GPL-3.0+ (espeak-ng, sanoTTS), MIT (whisper.cpp), BSD-3-Clause (kissfft)
LINUX_VOICE_ASSISTANT_CPP_LICENSE_FILES = \
	$(LINUX_VOICE_ASSISTANT_CPP_SUBDIR)/THIRD_PARTY_NOTICES.md \
	$(LINUX_VOICE_ASSISTANT_CPP_SUBDIR)/third_party/espeak-ng/COPYING \
	$(LINUX_VOICE_ASSISTANT_CPP_SUBDIR)/third_party/sanotts/LICENSE \
	$(LINUX_VOICE_ASSISTANT_CPP_SUBDIR)/third_party/whisper.cpp/LICENSE \
	$(LINUX_VOICE_ASSISTANT_CPP_SUBDIR)/third_party/microfrontend/LICENSE \
	$(LINUX_VOICE_ASSISTANT_CPP_SUBDIR)/third_party/microfrontend/LICENSE.kissfft

LINUX_VOICE_ASSISTANT_CPP_DEPENDENCIES = host-protobuf protobuf json-for-modern-cpp mpv ffmpeg webrtc-audio-processing libcurl avahi alsa-lib sendspin-cpp pulseaudio tr-afe

define LINUX_VOICE_ASSISTANT_CPP_USERS
	pulse -1 pulse -1 * /var/run/pulse - audio PulseAudio
endef

LINUX_VOICE_ASSISTANT_CPP_CONF_OPTS =
ifeq ($(BR2_PACKAGE_LINUX_VOICE_ASSISTANT_CPP_S1_SHERPA),y)
LINUX_VOICE_ASSISTANT_CPP_CONF_OPTS += -DCMAKE_CXX_FLAGS="$(TARGET_CXXFLAGS) -DCMCC_S1_SHERPA"
LINUX_VOICE_ASSISTANT_CPP_CONF_OPTS += -DCMCC_S1_PROTO_LITE=ON -DCMCC_S1_HA_ONLY=ON
# Generate C++ messages from the release pinned in the Speaker OS lockfile.
# The global protobuf option "log" collides with libm's log() in C++.
# Rename the descriptor symbol only. Keep its number and all wire fields unchanged.
define LINUX_VOICE_ASSISTANT_CPP_S1_PROTO
	for file in api.proto api_options.proto; do \
		$(INSTALL) -m 0644 $(BR2_EXTERNAL_CMCC_SPEAKER_PATH)/.cache/sources/esphome-2026.12.1-$$file \
			$(LINUX_VOICE_ASSISTANT_CPP_SRCDIR)/proto/$$file || exit 1; \
	done
	$(SED) 's/optional bool log = 1039/optional bool esphome_log = 1039/' $(LINUX_VOICE_ASSISTANT_CPP_SRCDIR)/proto/api_options.proto
	$(SED) 's/option (log) =/option (esphome_log) =/' $(LINUX_VOICE_ASSISTANT_CPP_SRCDIR)/proto/api.proto
endef
LINUX_VOICE_ASSISTANT_CPP_PRE_CONFIGURE_HOOKS += LINUX_VOICE_ASSISTANT_CPP_S1_PROTO
endif

ifeq ($(BR2_PACKAGE_LINUX_VOICE_ASSISTANT_CPP_DIAG_LOG),y)
LINUX_VOICE_ASSISTANT_CPP_CONF_OPTS += -DLVA_DIAG_LOG=ON
endif

# Remove upstream model payloads from incremental S1 builds.
define LINUX_VOICE_ASSISTANT_CPP_INSTALL_WAKEWORDS
	for engine in microwakeword openwakeword; do \
	    directory=$(TARGET_DIR)/usr/share/thirdreality/wakewords/$$engine; \
	    $(INSTALL) -d "$$directory"; \
	    for model in $(LINUX_VOICE_ASSISTANT_CPP_SRCDIR)/wakewords/$$engine/*; do \
	        if [ -f "$$model" ]; then unlink "$$directory/$${model##*/}" 2>/dev/null || true; fi; \
	    done; \
	done
endef
LINUX_VOICE_ASSISTANT_CPP_POST_INSTALL_TARGET_HOOKS += \
	LINUX_VOICE_ASSISTANT_CPP_INSTALL_WAKEWORDS

define LINUX_VOICE_ASSISTANT_CPP_INSTALL_TFLITE
	$(INSTALL) -D -m 0644 \
	    $(LINUX_VOICE_ASSISTANT_CPP_SRCDIR)/third_party/tflite_c/libtensorflowlite_c.so \
	    $(TARGET_DIR)/usr/lib/libtensorflowlite_c.so
endef
ifneq ($(BR2_PACKAGE_LINUX_VOICE_ASSISTANT_CPP_S1_SHERPA),y)
LINUX_VOICE_ASSISTANT_CPP_POST_INSTALL_TARGET_HOOKS += LINUX_VOICE_ASSISTANT_CPP_INSTALL_TFLITE
endif

define LINUX_VOICE_ASSISTANT_CPP_INSTALL_SOUNDS
	$(INSTALL) -d $(TARGET_DIR)/usr/share/thirdreality/sounds
	cp -f $(LINUX_VOICE_ASSISTANT_CPP_SRCDIR)/sounds/*.wav \
	      $(LINUX_VOICE_ASSISTANT_CPP_SRCDIR)/sounds/*.flac \
	      $(TARGET_DIR)/usr/share/thirdreality/sounds/
endef
LINUX_VOICE_ASSISTANT_CPP_POST_INSTALL_TARGET_HOOKS += \
	LINUX_VOICE_ASSISTANT_CPP_INSTALL_SOUNDS

# TTS data for the local voice backend. The STT model is not installed: LVA
# downloads it to /data/models/stt when the backend is first selected.
define LINUX_VOICE_ASSISTANT_CPP_INSTALL_VOICE_MODELS
	$(INSTALL) -d $(TARGET_DIR)/usr/share/thirdreality/tts
	cp -rf $(LINUX_VOICE_ASSISTANT_CPP_SRCDIR)/models/tts/espeak-ng-data \
	      $(TARGET_DIR)/usr/share/thirdreality/tts/
	cp -rf $(LINUX_VOICE_ASSISTANT_CPP_SRCDIR)/models/tts/amy \
	      $(TARGET_DIR)/usr/share/thirdreality/tts/
endef
ifneq ($(BR2_PACKAGE_LINUX_VOICE_ASSISTANT_CPP_S1_SHERPA),y)
LINUX_VOICE_ASSISTANT_CPP_POST_INSTALL_TARGET_HOOKS += LINUX_VOICE_ASSISTANT_CPP_INSTALL_VOICE_MODELS
endif

# Licence notices on the device (THIRD_PARTY_NOTICES.md).
LINUX_VOICE_ASSISTANT_CPP_LICENSE_DIR = \
	$(TARGET_DIR)/usr/share/thirdreality/licenses/linux-voice-assistant-cpp
define LINUX_VOICE_ASSISTANT_CPP_INSTALL_LICENSES
	$(INSTALL) -D -m 0644 $(LINUX_VOICE_ASSISTANT_CPP_SRCDIR)/THIRD_PARTY_NOTICES.md \
	    $(LINUX_VOICE_ASSISTANT_CPP_LICENSE_DIR)/THIRD_PARTY_NOTICES.md
	$(INSTALL) -D -m 0644 $(LINUX_VOICE_ASSISTANT_CPP_SRCDIR)/third_party/espeak-ng/COPYING \
	    $(LINUX_VOICE_ASSISTANT_CPP_LICENSE_DIR)/GPL-3.0.txt
	$(INSTALL) -D -m 0644 $(LINUX_VOICE_ASSISTANT_CPP_SRCDIR)/third_party/whisper.cpp/LICENSE \
	    $(LINUX_VOICE_ASSISTANT_CPP_LICENSE_DIR)/MIT-whisper.cpp.txt
	$(INSTALL) -D -m 0644 $(LINUX_VOICE_ASSISTANT_CPP_SRCDIR)/third_party/microfrontend/LICENSE \
	    $(LINUX_VOICE_ASSISTANT_CPP_LICENSE_DIR)/Apache-2.0.txt
	$(INSTALL) -D -m 0644 $(LINUX_VOICE_ASSISTANT_CPP_SRCDIR)/third_party/microfrontend/LICENSE.kissfft \
	    $(LINUX_VOICE_ASSISTANT_CPP_LICENSE_DIR)/BSD-3-Clause-kissfft.txt
endef
LINUX_VOICE_ASSISTANT_CPP_POST_INSTALL_TARGET_HOOKS += \
	LINUX_VOICE_ASSISTANT_CPP_INSTALL_LICENSES

# _sendspin._tcp is published by LVA itself while the Sendspin client runs
# (MdnsPublisher). Drop the static file older images installed.
define LINUX_VOICE_ASSISTANT_CPP_REMOVE_STATIC_SENDSPIN_SERVICE
	rm -f $(TARGET_DIR)/etc/avahi/services/sendspin.service
endef
LINUX_VOICE_ASSISTANT_CPP_POST_INSTALL_TARGET_HOOKS += \
	LINUX_VOICE_ASSISTANT_CPP_REMOVE_STATIC_SENDSPIN_SERVICE

define LINUX_VOICE_ASSISTANT_CPP_REMOVE_TOOLS
	rm -f $(addprefix $(TARGET_DIR)/usr/bin/,micro_features_dump tflite_inspect wake_word_dump aec_loopback_test afe_pcm_replay stt_wav_test tts_wav_test)
endef
LINUX_VOICE_ASSISTANT_CPP_POST_INSTALL_TARGET_HOOKS += LINUX_VOICE_ASSISTANT_CPP_REMOVE_TOOLS

$(eval $(cmake-package))

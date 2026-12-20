CMCC_WEB_VERSION = 1
CMCC_WEB_SITE = $(BR2_EXTERNAL_CMCC_SPEAKER_PATH)/app/webui
CMCC_WEB_SITE_METHOD = local
CMCC_WEB_LICENSE = GPL-2.0
CMCC_WEB_LICENSE_FILES = COPYING
CMCC_WEB_GOMOD = cmcc-speaker/webui
CMCC_WEB_DEPENDENCIES = alsa-lib
CMCC_WEB_GO_ENV = CGO_ENABLED=0
CMCC_WEB_LDFLAGS = -s -w
ifeq ($(BR2_PACKAGE_LINUX_VOICE_ASSISTANT_CPP_S1_SHERPA),y)
CMCC_WEB_TAGS += s1services
endif

define CMCC_WEB_VENDOR_MODULES
	cd $(@D) && $(HOST_GO_COMMON_ENV) GOFLAGS= GOPROXY=https://proxy.golang.org \
		$(GO_BIN) mod vendor
endef
CMCC_WEB_POST_RSYNC_HOOKS += CMCC_WEB_VENDOR_MODULES

define CMCC_WEB_BUILD_PCM
	$(TARGET_CC) $(TARGET_CFLAGS) $(TARGET_LDFLAGS) -fPIC -DPIC -shared $(@D)/pcm/pcm-cmccusereq.c -lasound -lm -o $(@D)/libasound_module_pcm_cmccusereq.so
endef
CMCC_WEB_POST_BUILD_HOOKS += CMCC_WEB_BUILD_PCM

define CMCC_WEB_INSTALL_TARGET_CMDS
	$(INSTALL) -D -m 0755 $(@D)/libasound_module_pcm_cmccusereq.so $(TARGET_DIR)/usr/lib/alsa-lib/libasound_module_pcm_cmccusereq.so
	$(INSTALL) -D -m 0755 $(@D)/bin/cmcc-web $(TARGET_DIR)/usr/bin/cmcc-web
	for script in dhcp dhcp-client network-time; do \
		$(INSTALL) -D -m 0755 $(@D)/$$script $(TARGET_DIR)/opt/cmcc-web/$$script; \
	done
endef

ifeq ($(BR2_mipsel),y)
# Buildroot's Go infrastructure does not list 32-bit MIPS. The application is
# pure Go and can use Go's static Linux/mipsle target without a cgo linker.
CMCC_WEB_DEPENDENCIES += host-go

ifeq ($(BR2_PACKAGE_SPEEXDSP),y)
CMCC_WEB_DEPENDENCIES += speexdsp
define CMCC_WEB_BUILD_MINI_ARRAY
	$(TARGET_CC) $(TARGET_CFLAGS) $(TARGET_LDFLAGS) -Wall -Wextra -Werror $(@D)/pcm/minis1-array.c -lasound -lspeexdsp -o $(@D)/mini-s1-array
endef
CMCC_WEB_POST_BUILD_HOOKS += CMCC_WEB_BUILD_MINI_ARRAY
define CMCC_WEB_INSTALL_MINI_ARRAY
	$(INSTALL) -D -m 0755 $(@D)/mini-s1-array $(TARGET_DIR)/usr/bin/mini-s1-array
endef
CMCC_WEB_POST_INSTALL_TARGET_HOOKS += CMCC_WEB_INSTALL_MINI_ARRAY
endif

define CMCC_WEB_BUILD_CMDS
	cd $(@D) && $(HOST_GO_COMMON_ENV) GOOS=linux GOARCH=mipsle GOMIPS=$(if $(filter y,$(BR2_MIPS_SOFT_FLOAT)),softfloat,hardfloat) \
		$(CMCC_WEB_GO_ENV) $(GO_BIN) build -trimpath -ldflags "$(CMCC_WEB_LDFLAGS)" \
		-o bin/cmcc-web .
endef

$(eval $(generic-package))
else
$(eval $(golang-package))
endif

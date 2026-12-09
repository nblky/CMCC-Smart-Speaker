################################################################################
#
# cmcc-factory-wake
#
################################################################################

CMCC_FACTORY_WAKE_VERSION = 1
CMCC_FACTORY_WAKE_SITE = $(BR2_EXTERNAL_CMCC_SPEAKER_PATH)/app/factory-wake
CMCC_FACTORY_WAKE_SITE_METHOD = local
CMCC_FACTORY_WAKE_LICENSE = GPL-2.0-only (helper), Proprietary (factory assets)
CMCC_FACTORY_WAKE_REDISTRIBUTE = NO

CMCC_FACTORY_WAKE_ASSETS = $(BR2_EXTERNAL_CMCC_SPEAKER_PATH)/.cache/cmcc-factory-wake
CMCC_FACTORY_WAKE_MANIFEST = $(BR2_EXTERNAL_CMCC_SPEAKER_PATH)/package/cmcc-factory-wake/assets.sha256
CMCC_FACTORY_WAKE_INSTALL_DIR = /opt/cmcc-factory-wake
# The private runtime is launched by the kernel in AArch32 mode.
CMCC_FACTORY_WAKE_BIN_ARCH_EXCLUDE = $(CMCC_FACTORY_WAKE_INSTALL_DIR)
CMCC_FACTORY_WAKE_ARMHF_LIBS = /usr/arm-linux-gnueabihf/lib
CMCC_FACTORY_WAKE_RUNTIME = ld-linux-armhf.so.3 libc.so.6 libm.so.6 libgcc_s.so.1 libstdc++.so.6

define CMCC_FACTORY_WAKE_BUILD_CMDS
	cd "$(CMCC_FACTORY_WAKE_ASSETS)" && sha256sum --check "$(CMCC_FACTORY_WAKE_MANIFEST)"
	arm-linux-gnueabihf-gcc -std=c11 -O2 -Wall -Wextra -Werror \
		-Wl,--dynamic-linker=$(CMCC_FACTORY_WAKE_INSTALL_DIR)/lib/ld-linux-armhf.so.3 \
		-L"$(CMCC_FACTORY_WAKE_ASSETS)/lib" -Wl,-rpath-link,$(CMCC_FACTORY_WAKE_ARMHF_LIBS) \
		$(@D)/listen.c -l:libsai_wakeup.so -l:libsai_po.so -o $(@D)/listen
endef

define CMCC_FACTORY_WAKE_INSTALL_TARGET_CMDS
	$(INSTALL) -D -m 0755 $(@D)/listen $(TARGET_DIR)$(CMCC_FACTORY_WAKE_INSTALL_DIR)/listen
	$(INSTALL) -D -m 0755 $(@D)/run $(TARGET_DIR)$(CMCC_FACTORY_WAKE_INSTALL_DIR)/run
	$(INSTALL) -d $(addprefix $(TARGET_DIR)$(CMCC_FACTORY_WAKE_INSTALL_DIR)/,lib models)
	$(INSTALL) -m 0755 $(addprefix $(CMCC_FACTORY_WAKE_ARMHF_LIBS)/,$(CMCC_FACTORY_WAKE_RUNTIME)) \
		$(TARGET_DIR)$(CMCC_FACTORY_WAKE_INSTALL_DIR)/lib/
	$(INSTALL) -m 0644 "$(CMCC_FACTORY_WAKE_ASSETS)/lib/"*.so \
		$(TARGET_DIR)$(CMCC_FACTORY_WAKE_INSTALL_DIR)/lib/
	$(INSTALL) -m 0644 "$(CMCC_FACTORY_WAKE_ASSETS)/models/"* \
		$(TARGET_DIR)$(CMCC_FACTORY_WAKE_INSTALL_DIR)/models/
endef

$(eval $(generic-package))

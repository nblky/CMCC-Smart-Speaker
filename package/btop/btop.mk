################################################################################
#
# btop
#
################################################################################

BTOP_VERSION = 1.4.8
BTOP_SITE = $(call github,aristocratos,btop,v$(BTOP_VERSION))
BTOP_LICENSE = Apache-2.0
BTOP_LICENSE_FILES = LICENSE

define BTOP_BUILD_CMDS
	$(TARGET_MAKE_ENV) $(MAKE) -C $(@D) \
		CXX="$(TARGET_CXX)" \
		CC="$(TARGET_CC)" \
		PLATFORM=Linux \
		ARCH=aarch64 \
		GPU_SUPPORT=false \
		STATIC=false \
		STRIP=false \
		QUIET=true \
		VERBOSE=true \
		THREADS=$(PARALLEL_JOBS) \
		OPTFLAGS="-Os -flto=auto" \
		ADDFLAGS="$(TARGET_CXXFLAGS) -ffunction-sections -fdata-sections" \
		LDFLAGS="$(TARGET_LDFLAGS) -Wl,--gc-sections" \
		btop
endef

define BTOP_INSTALL_TARGET_CMDS
	$(INSTALL) -D -m 0755 $(@D)/bin/btop $(TARGET_DIR)/usr/bin/btop
endef

$(eval $(generic-package))

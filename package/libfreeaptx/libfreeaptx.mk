# SPDX-License-Identifier: GPL-2.0-only
LIBFREEAPTX_VERSION = 0.2.2
LIBFREEAPTX_SITE = $(call github,regularhunter,libfreeaptx,$(LIBFREEAPTX_VERSION))
LIBFREEAPTX_LICENSE = LGPL-2.1+
LIBFREEAPTX_LICENSE_FILES = COPYING
LIBFREEAPTX_INSTALL_STAGING = YES

define LIBFREEAPTX_BUILD_CMDS
	$(TARGET_MAKE_ENV) $(MAKE) -C $(@D) $(TARGET_CONFIGURE_OPTS)
endef

define LIBFREEAPTX_INSTALL_STAGING_CMDS
	$(TARGET_MAKE_ENV) $(MAKE) -C $(@D) $(TARGET_CONFIGURE_OPTS) DESTDIR=$(STAGING_DIR) PREFIX=/usr install
endef

define LIBFREEAPTX_INSTALL_TARGET_CMDS
	$(INSTALL) -Dm755 $(@D)/libfreeaptx.so.$(LIBFREEAPTX_VERSION) $(TARGET_DIR)/usr/lib/libfreeaptx.so.0
endef

$(eval $(generic-package))

# Buildroot 2026.02 only wires libopenaptx. The external tree is included
# after the BlueALSA rules, so also order configure after staging on clean builds.
ifeq ($(BR2_PACKAGE_LIBFREEAPTX),y)
BLUEZ_ALSA_DEPENDENCIES += libfreeaptx
BLUEZ_ALSA_CONF_OPTS := $(filter-out --disable-aptx --disable-aptx-hd,$(BLUEZ_ALSA_CONF_OPTS))
BLUEZ_ALSA_CONF_OPTS += --with-libfreeaptx --enable-aptx --enable-aptx-hd
$(BLUEZ_ALSA_TARGET_CONFIGURE): | libfreeaptx
endif

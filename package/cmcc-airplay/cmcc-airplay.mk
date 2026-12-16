CMCC_AIRPLAY_VERSION = 5.6.3
CMCC_AIRPLAY_SITE = $(call github,mikebrady,shairport-sync,$(CMCC_AIRPLAY_VERSION))
CMCC_AIRPLAY_LICENSE = MIT, BSD-3-Clause
CMCC_AIRPLAY_LICENSE_FILES = LICENSES
CMCC_AIRPLAY_AUTORECONF = YES
CMCC_AIRPLAY_DEPENDENCIES = alsa-lib avahi cmcc-nqptp ffmpeg host-pkgconf libconfig libgcrypt libglib2 libplist libsodium openssl popt util-linux
CMCC_AIRPLAY_CONF_OPTS = --without-configfiles --with-alsa --with-avahi --with-ssl=openssl \
	--with-airplay-2 --with-dbus-interface

define CMCC_AIRPLAY_BOARD_PATCHES
	$(APPLY_PATCHES) $(@D) $(CMCC_AIRPLAY_PKGDIR)/patches
	$(INSTALL) -m 0644 $(CMCC_AIRPLAY_PKGDIR)/cmcc-airplay-volume.h \
		$(CMCC_AIRPLAY_PKGDIR)/../cmcc-dlna/cmcc-volume.h \
		$(CMCC_AIRPLAY_PKGDIR)/../cmcc-dlna/cmcc-cast-focus.h $(@D)/
endef
CMCC_AIRPLAY_POST_PATCH_HOOKS += CMCC_AIRPLAY_BOARD_PATCHES

define CMCC_AIRPLAY_INSTALL_TARGET_CMDS
	$(INSTALL) -D -m 0755 $(@D)/shairport-sync $(TARGET_DIR)/usr/bin/shairport-sync
	$(INSTALL) -D -m 0644 $(@D)/scripts/shairport-sync-dbus-policy.conf \
		$(TARGET_DIR)/etc/dbus-1/system.d/shairport-sync-dbus.conf
endef

define CMCC_AIRPLAY_USERS
	shairport-sync -1 audio -1 * /run/cmcc-airplay/home - - AirPlay receiver
endef

$(eval $(autotools-package))

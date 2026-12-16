CMCC_DLNA_VERSION = 8a99c64f5e7f29ca4107f4cf283251c1cfcec0d1
CMCC_DLNA_SITE = $(call github,hzeller,gmrender-resurrect,$(CMCC_DLNA_VERSION))
CMCC_DLNA_LICENSE = GPL-2.0+
CMCC_DLNA_LICENSE_FILES = COPYING
CMCC_DLNA_DEPENDENCIES = alsa-lib gstreamer1 gst1-plugins-base gst1-plugins-good libupnp
CMCC_DLNA_AUTORECONF = YES
CMCC_DLNA_CONF_ENV = LIBS=-lasound

define CMCC_DLNA_BOARD_PATCHES
	$(APPLY_PATCHES) $(@D) $(CMCC_DLNA_PKGDIR)/patches
	$(INSTALL) -m 0644 $(CMCC_DLNA_PKGDIR)/*.h $(CMCC_DLNA_PKGDIR)/cmcc-render-volume.inc $(@D)/src/
endef
CMCC_DLNA_POST_PATCH_HOOKS += CMCC_DLNA_BOARD_PATCHES

define CMCC_DLNA_USERS
	cmccdlna -1 audio -1 * /run/cmcc-dlna/home - - DLNA renderer
endef

$(eval $(autotools-package))

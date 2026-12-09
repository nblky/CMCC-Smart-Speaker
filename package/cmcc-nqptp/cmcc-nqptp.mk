# Shairport Sync 5.6.3 requires the version 11 shared-memory layout.
CMCC_NQPTP_VERSION = 1.2.9
CMCC_NQPTP_SITE = $(call github,mikebrady,nqptp,$(CMCC_NQPTP_VERSION))
CMCC_NQPTP_LICENSE = GPL-2.0
CMCC_NQPTP_LICENSE_FILES = LICENSE
CMCC_NQPTP_DEPENDENCIES = libconfig host-pkgconf
CMCC_NQPTP_AUTORECONF = YES

define CMCC_NQPTP_INSTALL_TARGET_CMDS
	$(INSTALL) -D -m 0755 $(@D)/nqptp $(TARGET_DIR)/usr/bin/nqptp
endef

define CMCC_NQPTP_INSTALL_INIT_SYSV
	$(INSTALL) -D -m 0755 package/nqptp/S90nqptp $(TARGET_DIR)/etc/init.d/S90nqptp
endef

$(eval $(autotools-package))

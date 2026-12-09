################################################################################
#
# tr-afe
#
################################################################################

TR_AFE_VERSION = a18e3cb6e715e3aefa7a834594c53c1ef8da9e55
TR_AFE_SITE = $(call github,nblky,voice-music-assistant,$(TR_AFE_VERSION))
TR_AFE_SOURCE = voice-music-assistant-$(TR_AFE_VERSION).tar.gz
TR_AFE_SUBDIR = buildroot/package/thirdreality/tr-afe
TR_AFE_LICENSE = Apache-2.0
TR_AFE_INSTALL_STAGING = YES
TR_AFE_INSTALL_TARGET = NO
TR_AFE_DEPENDENCIES = host-pkgconf webrtc-audio-processing

$(eval $(cmake-package))

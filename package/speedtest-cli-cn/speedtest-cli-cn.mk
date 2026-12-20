################################################################################
#
# speedtest-cli-cn
#
################################################################################

SPEEDTEST_CLI_CN_VERSION = v0.1.2
SPEEDTEST_CLI_CN_SITE = https://gitee.com/haiyuanzhang/speedtest_cli_cn/repository/archive
SPEEDTEST_CLI_CN_SOURCE = $(SPEEDTEST_CLI_CN_VERSION).tar.gz
SPEEDTEST_CLI_CN_LICENSE = MIT
SPEEDTEST_CLI_CN_LICENSE_FILES = LICENSE
SPEEDTEST_CLI_CN_DEPENDENCIES = host-rustc

SPEEDTEST_CLI_CN_ENV = \
	$(TARGET_MAKE_ENV) \
	CARGO_HOME=$(HOST_DIR)/share/cargo \
	CARGO_BUILD_TARGET=$(RUSTC_TARGET_NAME) \
	CARGO_TARGET_AARCH64_UNKNOWN_LINUX_GNU_LINKER="$(TARGET_CC)" \
	CC_aarch64_unknown_linux_gnu="$(TARGET_CC)" \
	AR_aarch64_unknown_linux_gnu="$(TARGET_AR)" \
	CFLAGS_aarch64_unknown_linux_gnu="$(TARGET_CFLAGS)" \
	HOST_CC="$(HOSTCC)" \
	PKG_CONFIG_ALLOW_CROSS=1 \
	CARGO_PROFILE_RELEASE_OPT_LEVEL=z \
	CARGO_PROFILE_RELEASE_PANIC=abort \
	CARGO_PROFILE_RELEASE_LTO=true \
	CARGO_PROFILE_RELEASE_CODEGEN_UNITS=1 \
	CARGO_PROFILE_RELEASE_STRIP=true \
	RUSTFLAGS="-C link-arg=-Wl,--gc-sections"

define SPEEDTEST_CLI_CN_BUILD_CMDS
	cd $(@D) && $(SPEEDTEST_CLI_CN_ENV) $(HOST_DIR)/bin/cargo build --release --target $(RUSTC_TARGET_NAME)
endef

define SPEEDTEST_CLI_CN_INSTALL_TARGET_CMDS
	$(INSTALL) -D -m 0755 $(@D)/target/$(RUSTC_TARGET_NAME)/release/speedtest_cli_cn \
		$(TARGET_DIR)/usr/bin/speedtest_cli_cn
endef

$(eval $(generic-package))

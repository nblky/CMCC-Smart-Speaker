# Explicit opt-in builds. Keep development artifacts out of the Buildroot tree.
SSERVERD_DIR := services/cmcc-sserverd
SSERVERD_OUT := $(OUTPUT)/sserverd
SSERVERD_TARGET := aarch64-unknown-linux-musl
SSERVERD_CARGO := --locked --manifest-path $(SSERVERD_DIR)/Cargo.toml

# A locally staged toolchain allows Homebrew Rust hosts to cross-build without rustup.
SSERVERD_LOCAL_RUSTC := $(CURDIR)/.cache/rust-s1/toolchain/bin/rustc
SSERVERD_RUSTC := $(or $(RUSTC),$(wildcard $(SSERVERD_LOCAL_RUSTC)),rustc)

.PHONY: sserverd sserverd-mcp test-sserverd
sserverd sserverd-mcp:
	RUSTC="$(SSERVERD_RUSTC)" CARGO_TARGET_AARCH64_UNKNOWN_LINUX_MUSL_LINKER=rust-lld \
		cargo build $(SSERVERD_CARGO) --target-dir $(SSERVERD_OUT)/$@ \
		--release --target $(SSERVERD_TARGET) $(if $(filter sserverd-mcp,$@),--features mcp)
	install -m 755 $(SSERVERD_OUT)/$@/$(SSERVERD_TARGET)/release/cmcc-sserverd $(SSERVERD_OUT)/cmcc-$@

test-sserverd:
	cargo test $(SSERVERD_CARGO) --target-dir $(SSERVERD_OUT)/target
	cargo test $(SSERVERD_CARGO) --target-dir $(SSERVERD_OUT)/target --all-features

.PHONY: test-sserverd-qemu
test-sserverd-qemu: sserverd sserverd-mcp
	@test -f "$(QEMU_KERNEL)" || { echo 'Set QEMU_KERNEL=/path/to/arm64/virt/Image' >&2; exit 1; }
	mkdir -p $(SSERVERD_OUT)/qemu
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" \
		-o $(SSERVERD_OUT)/qemu/init $(SSERVERD_DIR)/tests/qemu/init.go
	cd app/webui && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" \
		-o "$(abspath $(SSERVERD_OUT))/qemu/cmcc-web" .
	python3 $(SSERVERD_DIR)/tests/qemu/boot.py "$(QEMU_KERNEL)" $(SSERVERD_OUT)

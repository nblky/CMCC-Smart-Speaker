FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
    gcc-arm-linux-gnueabihf libc6-dev-armhf-cross \
    bc binutils build-essential ca-certificates cmake cpio file gawk git jq libplist-utils \
    patch perl python3 rsync unzip wget xxd xz-utils zstd \
    && rm -rf /var/lib/apt/lists/*

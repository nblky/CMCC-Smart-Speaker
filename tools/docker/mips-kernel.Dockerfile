FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
    bc bison build-essential bzip2 cpio flex gcc-mipsel-linux-gnu libelf-dev \
    libc6-dev-mipsel-cross libssl-dev u-boot-tools xz-utils \
    && rm -rf /var/lib/apt/lists/*
